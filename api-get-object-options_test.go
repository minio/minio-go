/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2015-2026 MinIO, Inc.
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
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Options are passed by value, so reading one object must not leave a Range or
// If-Match behind in the headers the caller reuses for the next one.
func TestGetObjectLeavesCallerOptionsUnchanged(t *testing.T) {
	payload := []byte("0123456789abcdefghij")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"`+filepath.Base(r.URL.Path)+`"`)
		http.ServeContent(w, r, "object", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	t.Cleanup(srv.Close)

	clnt, err := New(strings.TrimPrefix(srv.URL, "http://"), &Options{Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	get := func(t *testing.T, object string, opts GetObjectOptions, read func(*Object) error) {
		t.Helper()
		obj, err := clnt.GetObject(ctx, "bucket", object, opts)
		if err != nil {
			t.Fatal(err)
		}
		defer obj.Close()
		if err := read(obj); err != nil {
			t.Fatal(err)
		}
	}

	testCases := []struct {
		name   string
		header string
		use    func(*testing.T, GetObjectOptions)
	}{
		{
			name: "ReadAt",
			use: func(t *testing.T, opts GetObjectOptions) {
				get(t, "first", opts, func(obj *Object) error {
					_, err := obj.ReadAt(make([]byte, 4), 2)
					return err
				})
			},
		},
		{
			name: "Seek then Read",
			use: func(t *testing.T, opts GetObjectOptions) {
				get(t, "first", opts, func(obj *Object) error {
					if _, err := obj.Seek(5, io.SeekStart); err != nil {
						return err
					}
					_, err := io.ReadFull(obj, make([]byte, 4))
					return err
				})
			},
		},
		{
			name:   "Seek keeps the caller's range",
			header: "bytes=0-9",
			use: func(t *testing.T, opts GetObjectOptions) {
				get(t, "first", opts, func(obj *Object) error {
					if _, err := obj.Seek(5, io.SeekStart); err != nil {
						return err
					}
					_, err := io.ReadFull(obj, make([]byte, 4))
					return err
				})
			},
		},
		{
			name: "FGetObject resuming a partial download",
			use: func(t *testing.T, opts GetObjectOptions) {
				dst := filepath.Join(t.TempDir(), "first")
				part := filepath.Join(filepath.Dir(dst), sum256Hex([]byte("firstfirst"))+".part.minio")
				if err := os.WriteFile(part, payload[:8], 0o600); err != nil {
					t.Fatal(err)
				}
				if err := clnt.FGetObject(ctx, "bucket", "first", dst, opts); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(dst)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, payload) {
					t.Fatalf("resumed file = %q, want %q", got, payload)
				}
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var opts GetObjectOptions
			opts.Set("x-amz-expected-bucket-owner", "123456789012")
			if tc.header != "" {
				opts.Set("Range", tc.header)
			}
			want := maps.Clone(opts.headers)

			tc.use(t, opts)

			if !maps.Equal(opts.headers, want) {
				t.Errorf("caller's headers = %v, want %v", opts.headers, want)
			}
		})
	}

	t.Run("reused for a second object", func(t *testing.T) {
		var opts GetObjectOptions
		opts.Set("x-amz-expected-bucket-owner", "123456789012")

		get(t, "first", opts, func(obj *Object) error {
			_, err := obj.ReadAt(make([]byte, 4), 0)
			return err
		})
		get(t, "second", opts, func(obj *Object) error {
			got, err := io.ReadAll(obj)
			if err == nil && !bytes.Equal(got, payload) {
				t.Errorf("second read = %q, want %q", got, payload)
			}
			return err
		})
	})
}
