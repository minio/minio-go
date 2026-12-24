/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2026 MinIO, Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package minio

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

// encodeSelectMessage builds one event-stream message as sent by SelectObjectContent.
func encodeSelectMessage(headers map[string]string, payload []byte) []byte {
	var hdr bytes.Buffer
	for k, v := range headers {
		hdr.WriteByte(byte(len(k) + 1))
		hdr.WriteString(":" + k)
		hdr.WriteByte(7) // string value type
		binary.Write(&hdr, binary.BigEndian, uint16(len(v)))
		hdr.WriteString(v)
	}

	var msg bytes.Buffer
	binary.Write(&msg, binary.BigEndian, uint32(16+hdr.Len()+len(payload)))
	binary.Write(&msg, binary.BigEndian, uint32(hdr.Len()))
	binary.Write(&msg, binary.BigEndian, crc32.ChecksumIEEE(msg.Bytes()))
	msg.Write(hdr.Bytes())
	msg.Write(payload)
	binary.Write(&msg, binary.BigEndian, crc32.ChecksumIEEE(msg.Bytes()))
	return msg.Bytes()
}

// exclusiveBody fails the test if Read or Close runs while another Read or
// Close is in progress. Decompressing bodies (for example the zstd reader in
// gzhttp) are not safe for concurrent use and panic when this happens. It
// also counts Close calls and exposes the unread remainder, so a test can
// check that the body was drained and closed exactly once.
type exclusiveBody struct {
	r          *bytes.Reader
	inUse      atomic.Int32
	concurrent atomic.Bool
	closes     atomic.Int32
}

func (b *exclusiveBody) enter() {
	if b.inUse.Add(1) > 1 {
		b.concurrent.Store(true)
	}
	time.Sleep(time.Millisecond) // widen the window for overlapping calls
}

func (b *exclusiveBody) exit() { b.inUse.Add(-1) }

func (b *exclusiveBody) Read(p []byte) (int, error) {
	b.enter()
	defer b.exit()
	return b.r.Read(p)
}

func (b *exclusiveBody) Close() error {
	b.enter()
	defer b.exit()
	b.closes.Add(1)
	return nil
}

func TestSelectResultsCloseDoesNotReadConcurrently(t *testing.T) {
	var stream bytes.Buffer
	for i := 0; i < 20; i++ {
		stream.Write(encodeSelectMessage(map[string]string{
			"message-type": "event",
			"event-type":   "Records",
			"content-type": "application/octet-stream",
		}, []byte("row\n")))
	}
	stream.Write(encodeSelectMessage(map[string]string{
		"message-type": "event",
		"event-type":   "End",
	}, nil))
	streamBytes := stream.Bytes()

	for i := 0; i < 20; i++ {
		body := &exclusiveBody{r: bytes.NewReader(streamBytes)}
		res, err := NewSelectResults(&http.Response{StatusCode: http.StatusOK, Body: body}, "bucket")
		if err != nil {
			t.Fatal(err)
		}

		// Read part of the results, then close early, as `mc sql` does
		// once it has printed what it needs.
		buf := make([]byte, 8)
		if _, err := io.ReadFull(res, buf); err != nil {
			t.Fatal(err)
		}
		if err := res.Close(); err != nil {
			t.Fatal(err)
		}

		if body.concurrent.Load() {
			t.Fatalf("run %d: response body was read or closed concurrently", i)
		}
		// Close must leave the body drained and closed, as closeResponse
		// does, so the connection can be reused.
		if n := body.closes.Load(); n != 1 {
			t.Fatalf("run %d: response body closed %d times, want 1", i, n)
		}
		if n := body.r.Len(); n != 0 {
			t.Fatalf("run %d: %d bytes of the response body were left unread", i, n)
		}
	}
}

// TestSelectResultsShortReads verifies that the event stream is parsed
// correctly when the response body returns fewer bytes than requested, as a
// network connection does when a message is split across reads.
func TestSelectResultsShortReads(t *testing.T) {
	var stream bytes.Buffer
	stream.Write(encodeSelectMessage(map[string]string{
		"message-type": "event",
		"event-type":   "Records",
		"content-type": "application/octet-stream",
	}, []byte("row\n")))
	stream.Write(encodeSelectMessage(map[string]string{
		"message-type": "event",
		"event-type":   "End",
	}, nil))

	body := io.NopCloser(iotest.OneByteReader(&stream))
	res, err := NewSelectResults(&http.Response{StatusCode: http.StatusOK, Body: body}, "bucket")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()

	got, err := io.ReadAll(res)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "row\n" {
		t.Fatalf("expected %q, got %q", "row\n", got)
	}
}

// TestSelectResultsTruncated verifies that results which stop before the End
// event are never reported as complete, wherever the stream is cut.
func TestSelectResultsTruncated(t *testing.T) {
	records := encodeSelectMessage(map[string]string{
		"message-type": "event",
		"event-type":   "Records",
		"content-type": "application/octet-stream",
	}, []byte("row\n"))
	end := encodeSelectMessage(map[string]string{
		"message-type": "event",
		"event-type":   "End",
	}, nil)
	stream := append(records, end...)

	// The End event is acted on once its headers are read, before its CRC.
	for n := 0; n <= len(stream)-4; n++ {
		body := io.NopCloser(bytes.NewReader(stream[:n]))
		res, err := NewSelectResults(&http.Response{StatusCode: http.StatusOK, Body: body}, "bucket")
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.ReadAll(res)
		res.Close()
		if n < len(stream)-4 && err != io.ErrUnexpectedEOF {
			t.Errorf("cut after %d of %d bytes: expected %v, got %v", n, len(stream), io.ErrUnexpectedEOF, err)
		}
		if n == len(stream)-4 && err != nil {
			t.Errorf("complete stream: unexpected error %v", err)
		}
	}
}
