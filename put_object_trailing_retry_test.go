/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2015-2017 MinIO, Inc.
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
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

// flakyPartTransport fails the connection once while the given part is being
// sent, after reading part of its body.
type flakyPartTransport struct {
	part   string
	base   http.RoundTripper
	mu     sync.Mutex
	sent   map[string]int
	failed bool
}

func (f *flakyPartTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	part := req.URL.Query().Get("partNumber")
	if part != "" {
		f.mu.Lock()
		if f.sent == nil {
			f.sent = map[string]int{}
		}
		f.sent[part]++
		fail := part == f.part && !f.failed
		if fail {
			f.failed = true
		}
		f.mu.Unlock()
		if fail {
			_, _ = io.CopyN(io.Discard, req.Body, 1<<20)
			req.Body.Close()
			return nil, errors.New("connection reset by peer")
		}
	}
	return f.base.RoundTrip(req)
}

// decodeAWSChunked splits an aws-chunked body into the payload and the
// trailing header lines.
func decodeAWSChunked(t *testing.T, body []byte) ([]byte, map[string]string) {
	t.Helper()
	var payload []byte
	for {
		i := bytes.Index(body, []byte("\r\n"))
		if i < 0 {
			t.Fatalf("chunk header is not terminated: %q", body)
		}
		// A signed chunk header can carry chunk extensions after the size,
		// such as "10000;chunk-signature=...".
		header := string(body[:i])
		if j := strings.IndexAny(header, "; \t"); j >= 0 {
			header = header[:j]
		}
		size, err := strconv.ParseInt(header, 16, 64)
		if err != nil {
			t.Fatalf("invalid chunk size %q: %v", body[:i], err)
		}
		body = body[i+2:]
		if size == 0 {
			break
		}
		if int64(len(body)) < size {
			t.Fatalf("body ends inside a chunk of %d bytes", size)
		}
		payload = append(payload, body[:size]...)
		body = body[size:]
		if !bytes.HasPrefix(body, []byte("\r\n")) {
			t.Fatalf("chunk of %d bytes is not followed by CRLF", size)
		}
		body = body[2:]
	}
	trailer := map[string]string{}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			t.Fatalf("invalid trailer line %q", line)
		}
		trailer[strings.ToLower(key)] = strings.TrimSpace(value)
	}
	return payload, trailer
}

// TestPutObjectMultipartRetriesPartWithTrailingHeaders verifies that a part of
// a multipart upload is sent again after a connection error when the client
// computes trailing checksums, and that the retried part still carries its
// data and the checksum of that data.
// Regression test for https://github.com/minio/minio-go/issues/2411
// failingSeekProgress is a progress reader that accepts all reads but
// returns an error if the SDK tries to seek it.
type failingSeekProgress struct {
	read atomic.Int64
}

func (p *failingSeekProgress) Read(b []byte) (int, error) {
	p.read.Add(int64(len(b)))
	return len(b), nil
}

func (p *failingSeekProgress) Seek(int64, int) (int64, error) {
	return 0, errors.New("progress reader cannot seek")
}

// TestPutObjectMultipartTrailingChecksumSkipsInitialRewind verifies that a
// freshly created part with trailing checksums is sent without an initial
// rewind, so a readable progress hook whose Seek fails does not break the
// upload.
func TestPutObjectMultipartTrailingChecksumSkipsInitialRewind(t *testing.T) {
	var (
		mu           sync.Mutex
		payloadBytes int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Has("uploads"):
			w.Write([]byte(`<InitiateMultipartUploadResult><UploadId>id</UploadId></InitiateMultipartUploadResult>`))
		case r.Method == http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			payload, trailer := decodeAWSChunked(t, body)
			if len(payload) == 0 || trailer[ChecksumCRC32C.Key()] == "" {
				http.Error(w, "missing payload or checksum trailer", http.StatusBadRequest)
				return
			}
			mu.Lock()
			payloadBytes += len(payload)
			mu.Unlock()
			w.Header().Set("ETag", `"etag"`)
		case r.Method == http.MethodPost:
			w.Write([]byte(`<CompleteMultipartUploadResult><Bucket>bucket</Bucket></CompleteMultipartUploadResult>`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	progress := &failingSeekProgress{}
	clnt, err := New(srv.Listener.Addr().String(), &Options{
		Creds:           credentials.NewStaticV4("foo", "foo12345", ""),
		Region:          "us-east-1",
		TrailingHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !clnt.trailingHeaderSupport {
		t.Fatal("client does not compute trailing checksums")
	}

	const partSize = 5 << 20
	data := bytes.Repeat([]byte("a"), 6<<20)
	if _, err := clnt.PutObject(context.Background(), "bucket", "object",
		bytes.NewReader(data), int64(len(data)),
		PutObjectOptions{PartSize: partSize, Progress: progress}); err != nil {
		t.Fatalf("PutObject failed: %v", err)
	}
	if progress.read.Load() == 0 {
		t.Fatal("progress reader was not read")
	}
	mu.Lock()
	defer mu.Unlock()
	if payloadBytes != len(data) {
		t.Fatalf("server received %d payload bytes, want %d", payloadBytes, len(data))
	}
}

func TestPutObjectMultipartRetriesPartWithTrailingHeaders(t *testing.T) {
	var (
		mu       sync.Mutex
		bodies   = map[string][]byte{}
		trailers = map[string]map[string]string{}
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Has("uploads"):
			w.Write([]byte(`<InitiateMultipartUploadResult><UploadId>id</UploadId></InitiateMultipartUploadResult>`))
		case r.Method == http.MethodPut:
			part := r.URL.Query().Get("partNumber")
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			payload, trailer := decodeAWSChunked(t, body)
			mu.Lock()
			bodies[part] = payload
			trailers[part] = trailer
			mu.Unlock()
			w.Header().Set("ETag", `"etag"`)
		case r.Method == http.MethodPost:
			w.Write([]byte(`<CompleteMultipartUploadResult><Bucket>bucket</Bucket></CompleteMultipartUploadResult>`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	transport := &flakyPartTransport{part: "2", base: http.DefaultTransport}
	clnt, err := New(srv.Listener.Addr().String(), &Options{
		Creds:           credentials.NewStaticV4("foo", "foo12345", ""),
		Region:          "us-east-1",
		Transport:       transport,
		TrailingHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !clnt.trailingHeaderSupport {
		t.Fatal("client does not compute trailing checksums")
	}

	const partSize = 5 << 20
	data := make([]byte, 11<<20) // 5, 5 and 1 MiB parts
	// Deterministic fill whose period is longer than one part, so no two parts are
	// identical: a retry that resends the wrong part then fails the checks.
	seed := uint32(1)
	for i := range data {
		seed = seed*1664525 + 1013904223
		data[i] = byte(seed >> 24)
	}
	if _, err := clnt.PutObject(context.Background(), "bucket", "object",
		bytes.NewReader(data), int64(len(data)), PutObjectOptions{PartSize: partSize}); err != nil {
		t.Fatalf("PutObject failed: %v", err)
	}

	transport.mu.Lock()
	defer transport.mu.Unlock()
	if got := transport.sent["2"]; got != 2 {
		t.Fatalf("part 2 was sent %d time(s), want 2 (failed once, then retried)", got)
	}
	for part, n := range transport.sent {
		if part != "2" && n != 1 {
			t.Fatalf("part %s was sent %d time(s), want 1", part, n)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	want := map[string][]byte{
		"1": data[:partSize],
		"2": data[partSize : 2*partSize],
		"3": data[2*partSize:],
	}
	for part, payload := range want {
		if !bytes.Equal(bodies[part], payload) {
			t.Errorf("part %s body has %d bytes and does not match the object data", part, len(bodies[part]))
		}
		hasher := ChecksumCRC32C.Hasher()
		hasher.Write(payload)
		wantChecksum := base64.StdEncoding.EncodeToString(hasher.Sum(nil))
		if got := trailers[part][ChecksumCRC32C.Key()]; got != wantChecksum {
			t.Errorf("part %s trailer %s = %q, want %q", part, ChecksumCRC32C.Key(), got, wantChecksum)
		}
	}
}

// TestCorePutObjectPartRewindsOffsetReader verifies that Core.PutObjectPart
// keeps its initial rewind for a caller-provided reader, which may be
// positioned at a non-zero offset, while internal multipart callers skip the
// rewind on their freshly created part readers.
func TestCorePutObjectPartRewindsOffsetReader(t *testing.T) {
	bodyCh := make(chan []byte, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		bodyCh <- body
		w.Header().Set("ETag", `"etag"`)
	}))
	defer srv.Close()

	core, err := NewCore(srv.Listener.Addr().String(), &Options{
		Creds:     credentials.NewStaticV4("foo", "foo12345", ""),
		Region:    "us-east-1",
		Secure:    true,
		Transport: srv.Client().Transport,
	})
	if err != nil {
		t.Fatal(err)
	}

	reader := bytes.NewReader([]byte("abcdef"))
	if _, err := reader.Seek(3, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := core.PutObjectPart(context.Background(), "bucket", "object", "upload-id", 1,
		reader, 6, PutObjectPartOptions{}); err != nil {
		t.Fatalf("PutObjectPart failed: %v", err)
	}
	if got := string(<-bodyCh); got != "abcdef" {
		t.Fatalf("server received %q, want %q", got, "abcdef")
	}
}
