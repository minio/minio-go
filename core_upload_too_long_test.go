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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

// The high-level PutObject rejects a reader that holds more than the
// declared size with EntityTooLarge (#2334), but the low-level Core
// upload methods send the same reader straight to the server: the call
// fails with net/http's raw ContentLength mismatch instead.
func TestCorePutObjectLongerReader(t *testing.T) {
	const size = 1024
	var started, complete atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Add(1)
		if _, err := io.Copy(io.Discard, r.Body); err == nil {
			complete.Add(1)
		}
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

	// Hide ReadAt and Seek so the reader is sent as is.
	r := struct{ io.Reader }{bytes.NewReader(make([]byte, size+1))}
	_, err = core.PutObject(t.Context(), "bucket", "object", r, size, "", "", PutObjectOptions{})
	if err == nil {
		t.Fatal("expected an error for a reader longer than the declared size, got nil")
	}
	errResp := ToErrorResponse(err)
	if errResp.Code != EntityTooLarge {
		t.Fatalf("error code = %q, want %q (err: %v)", errResp.Code, EntityTooLarge, err)
	}
	if !strings.Contains(errResp.Message, "given for it") {
		t.Fatalf("error message = %q, want it to contain %q", errResp.Message, "given for it")
	}
	if n := complete.Load(); n != 0 {
		t.Errorf("requests with a complete body = %d, want 0", n)
	}
}

func TestCorePutObjectPartLongerReader(t *testing.T) {
	const size = 1024
	var started, complete atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Add(1)
		if _, err := io.Copy(io.Discard, r.Body); err == nil {
			complete.Add(1)
		}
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

	// Hide ReadAt and Seek so the reader is sent as is.
	r := struct{ io.Reader }{bytes.NewReader(make([]byte, size+1))}
	_, err = core.PutObjectPart(t.Context(), "bucket", "object", "upload-id", 1, r, size, PutObjectPartOptions{})
	if err == nil {
		t.Fatal("expected an error for a reader longer than the declared size, got nil")
	}
	errResp := ToErrorResponse(err)
	if errResp.Code != EntityTooLarge {
		t.Fatalf("error code = %q, want %q (err: %v)", errResp.Code, EntityTooLarge, err)
	}
	if !strings.Contains(errResp.Message, "given for it") {
		t.Fatalf("error message = %q, want it to contain %q", errResp.Message, "given for it")
	}
	if n := complete.Load(); n != 0 {
		t.Errorf("requests with a complete body = %d, want 0", n)
	}
}

func TestCorePutObjectExactSizeReader(t *testing.T) {
	const size = 1024
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Errorf("server failed to read body: %v", err)
		}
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

	r := struct{ io.Reader }{bytes.NewReader(make([]byte, size))}
	if _, err = core.PutObject(t.Context(), "bucket", "object", r, size, "", "", PutObjectOptions{}); err != nil {
		t.Fatalf("exact-size reader should succeed, got %v", err)
	}

	r = struct{ io.Reader }{bytes.NewReader(make([]byte, size))}
	if _, err = core.PutObjectPart(t.Context(), "bucket", "object", "upload-id", 1, r, size, PutObjectPartOptions{}); err != nil {
		t.Fatalf("exact-size part reader should succeed, got %v", err)
	}
}
