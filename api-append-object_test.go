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
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

// appendServer holds a single object and implements just enough of the append
// API for it: HEAD reports the current size, PUT appends at the write offset.
type appendServer struct {
	mu      sync.Mutex
	object  []byte
	appends []int // size of each append request
}

func (s *appendServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	w.Header().Set("ETag", `"etag"`)
	switch r.Method {
	case http.MethodHead:
		w.Header().Set("Content-Length", strconv.Itoa(len(s.object)))
		w.Header().Set("Last-Modified", "Thu, 01 Jan 2026 00:00:00 GMT")
	case http.MethodPut:
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Header.Get("x-amz-write-offset-bytes") != strconv.Itoa(len(s.object)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.object = append(s.object, body...)
		s.appends = append(s.appends, len(body))
		w.Header().Set("x-amz-object-size", strconv.Itoa(len(s.object)))
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

func TestAppendObjectChunkSize(t *testing.T) {
	const (
		mib      = 1 << 20
		chunk    = 5 * mib
		existing = 3
	)

	errRead := errors.New("read failed")

	testCases := []struct {
		name       string
		dataSize   int
		objectSize int64
		plain      bool  // hide the reader's Seek method
		readErr    error // returned once the data is used up
		appends    []int
		wantErr    error
		wantCode   string
	}{
		{name: "known size, short last chunk", dataSize: 12 * mib, objectSize: 12 * mib, appends: []int{chunk, chunk, 2 * mib}},
		{name: "known size, exact multiple", dataSize: 10 * mib, objectSize: 10 * mib, appends: []int{chunk, chunk}},
		{name: "known size, exact multiple, not seekable", dataSize: 10 * mib, objectSize: 10 * mib, plain: true, appends: []int{chunk, chunk}},
		{name: "known size, longer reader", dataSize: 13 * mib, objectSize: 12 * mib, appends: []int{chunk, chunk}, wantCode: EntityTooLarge},
		{name: "known size, longer reader, exact multiple", dataSize: 11 * mib, objectSize: 10 * mib, appends: []int{chunk}, wantCode: EntityTooLarge},
		{name: "zero size", dataSize: 7 * mib, objectSize: 0, appends: []int{0}},
		{name: "unknown size, short last chunk", dataSize: 12 * mib, objectSize: -1, appends: []int{chunk, chunk, 2 * mib}},
		{name: "unknown size, exact multiple", dataSize: 10 * mib, objectSize: -1, appends: []int{chunk, chunk}},
		{name: "unknown size, less than a chunk", dataSize: mib, objectSize: -1, appends: []int{mib}},
		{name: "unknown size, empty reader", dataSize: 0, objectSize: -1, appends: []int{0}},
		{name: "reader ends inside a chunk", dataSize: 7 * mib, objectSize: 12 * mib, appends: []int{chunk}, wantErr: io.ErrUnexpectedEOF},
		{name: "reader ends between chunks", dataSize: 5 * mib, objectSize: 12 * mib, appends: []int{chunk}, wantErr: io.ErrUnexpectedEOF},
		{name: "unknown size, read error", dataSize: 7 * mib, objectSize: -1, readErr: errRead, appends: []int{chunk}, wantErr: errRead},
		{name: "unknown size, interrupted source", dataSize: 7 * mib, objectSize: -1, readErr: io.ErrUnexpectedEOF, appends: []int{chunk}, wantErr: io.ErrUnexpectedEOF},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			server := &appendServer{object: []byte("old")}
			srv := httptest.NewTLSServer(server)
			defer srv.Close()

			c, err := New(srv.Listener.Addr().String(), &Options{
				Creds:           credentials.NewStaticV4("accesskey", "secretkey", ""),
				Secure:          true,
				Transport:       srv.Client().Transport,
				Region:          "us-east-1",
				TrailingHeaders: true,
			})
			if err != nil {
				t.Fatal(err)
			}

			data := make([]byte, testCase.dataSize)
			for i := range data {
				data[i] = byte(i % 251)
			}

			var reader io.Reader = bytes.NewReader(data)
			if testCase.readErr != nil {
				reader = io.MultiReader(reader, iotest.ErrReader(testCase.readErr))
			}
			if testCase.plain {
				reader = struct{ io.Reader }{reader}
			}

			info, err := c.AppendObject(context.Background(), "bucket", "object", reader, testCase.objectSize,
				AppendObjectOptions{ChunkSize: chunk, DisableContentSha256: true})
			switch {
			case testCase.wantCode != "":
				if code := ToErrorResponse(err).Code; code != testCase.wantCode {
					t.Fatalf("error = %v, want code %s", err, testCase.wantCode)
				}
			case err != testCase.wantErr:
				t.Fatalf("error = %v, want %v", err, testCase.wantErr)
			}

			server.mu.Lock()
			defer server.mu.Unlock()

			if !slices.Equal(server.appends, testCase.appends) {
				t.Errorf("appends = %v, want %v", server.appends, testCase.appends)
			}
			if testCase.wantErr != nil || testCase.wantCode != "" {
				return
			}
			appended := 0
			for _, n := range testCase.appends {
				appended += n
			}
			if want := append([]byte("old"), data[:appended]...); !bytes.Equal(server.object, want) {
				t.Errorf("object has %d bytes that do not match the %d expected", len(server.object), len(want))
			}
			if info.Size != int64(existing+appended) {
				t.Errorf("info.Size = %d, want %d", info.Size, existing+appended)
			}
		})
	}
}
