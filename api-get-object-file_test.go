/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2025 MinIO, Inc.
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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFGetObjectReturnSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Etag", "abc123")
		w.Write([]byte("12345"))
	}))
	defer srv.Close()

	// New - instantiate minio client with options
	clnt, err := New(srv.Listener.Addr().String(), &Options{
		Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	localFilePath := filepath.Join(t.TempDir(), "minio_test_fgetobject_file")

	err = clnt.FGetObject(context.Background(), "bucketName", "objectName", localFilePath, GetObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}

	buf, err := os.ReadFile(localFilePath)
	if err != nil {
		t.Fatalf("Expected 'nil', got %v", err)
	}

	if len(buf) != 5 {
		t.Fatalf("Expected read bytes '5', got %v", len(buf))
	}
}

func TestFGetObjectReturnSuccessIfFileNameLengthIs255(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		w.Header().Set("Content-Length", "5")
		w.Header().Set("Etag", "abc123")
		w.Write([]byte("12345"))
	}))
	defer srv.Close()

	// New - instantiate minio client with options
	clnt, err := New(srv.Listener.Addr().String(), &Options{
		Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	localFilePath := filepath.Join(t.TempDir(), strings.Repeat("a", 255))
	if len(filepath.Base(localFilePath)) != 255 {
		t.Fatalf("Expected file name length 255, got %v", len(filepath.Base(localFilePath)))
	}

	err = clnt.FGetObject(context.Background(), "bucketName", "objectName", localFilePath, GetObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}

	buf, err := os.ReadFile(localFilePath)
	if err != nil {
		t.Fatalf("Expected 'nil', got %v", err)
	}

	if len(buf) != 5 {
		t.Fatalf("Expected read bytes '5', got %v", len(buf))
	}
}

func TestFGetObjectConcurrentSamePath(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out")
	body := []byte("file contents")
	t.Run("fresh", func(t *testing.T) {
		testConcurrentFGetObject(t, body, dst, dst, 0)
	})
	t.Run("resume with directory alias", func(t *testing.T) {
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Skipf("cannot create a directory symlink: %v", err)
		}
		part := filepath.Join(dir, sum256Hex([]byte("out"+"checksum-stub-etag"))+".part.minio")
		if err := os.WriteFile(part, body[:5], 0o600); err != nil {
			t.Fatal(err)
		}
		testConcurrentFGetObject(t, body, dst, filepath.Join(alias, "out"), 1)
	})
}

func testConcurrentFGetObject(t *testing.T, body []byte, first, second string, wantResumes int32) {
	var gets, resumes atomic.Int32
	bothPartsOpen := make(chan struct{})
	stub := checksumStub{body: body}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if r.Header.Get("Range") != "" {
				resumes.Add(1)
			}
			if gets.Add(1) == 2 {
				close(bothPartsOpen)
			}
			select {
			case <-bothPartsOpen:
			case <-r.Context().Done():
				return
			}
		}
		stub.ServeHTTP(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	errs := make(chan error, 2)
	for _, dst := range []string{first, second} {
		c, err := New(srv.Listener.Addr().String(), &Options{Region: "us-east-1"})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			errs <- c.FGetObject(ctx, "bkt", "obj", dst, GetObjectOptions{})
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if n := resumes.Load(); n != wantResumes {
		t.Errorf("got %d ranged requests, want %d", n, wantResumes)
	}
	got, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Errorf("downloaded %q, want %q", got, body)
	}
	entries, err := os.ReadDir(filepath.Dir(first))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("unexpected files after download: %v", entries)
	}
}
