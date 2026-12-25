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
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/klauspost/compress/s2"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// TestPutObjectsSnowballSkipErrs verifies that SkipErrs leaves out the objects
// which cannot be read, and only those.
func TestPutObjectsSnowballSkipErrs(t *testing.T) {
	errRead := errors.New("read failure")
	for _, inMemory := range []bool{true, false} {
		for _, compress := range []bool{true, false} {
			for _, skipErrs := range []bool{true, false} {
				t.Run(fmt.Sprintf("inMemory=%v,compress=%v,skipErrs=%v", inMemory, compress, skipErrs), func(t *testing.T) {
					tmpDir := t.TempDir()
					// Windows uses TMP or TEMP.
					for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
						t.Setenv(env, tmpDir)
					}
					var got []string
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						// The archive has no trailer, so the reader ends with io.EOF
						// after the last entry.
						var body io.Reader = r.Body
						if compress {
							body = s2.NewReader(body)
						}
						tr := tar.NewReader(body)
						for {
							hdr, err := tr.Next()
							if err == io.EOF {
								break
							}
							if err != nil {
								t.Errorf("invalid archive: %v", err)
								break
							}
							data, err := io.ReadAll(tr)
							if err != nil {
								t.Errorf("invalid entry %s: %v", hdr.Name, err)
								break
							}
							got = append(got, hdr.Name+"="+string(data))
						}
					}))
					defer srv.Close()

					clnt, err := New(strings.TrimPrefix(srv.URL, "http://"), &Options{
						Creds:  credentials.NewStaticV4("accesskey", "secretkey", ""),
						Region: "us-east-1",
					})
					if err != nil {
						t.Fatal(err)
					}

					closed := 0
					objs := make(chan SnowballObject, 6)
					for _, obj := range []SnowballObject{
						{Key: "first", Size: 5, Content: strings.NewReader("hello")},
						{Key: "error", Size: 5, Content: io.MultiReader(strings.NewReader("he"), iotest.ErrReader(errRead))},
						{Key: "short", Size: 5, Content: strings.NewReader("hell")},
						{Key: "long", Size: 5, Content: strings.NewReader("hello world")},
						{Key: "empty", Size: 0, Content: strings.NewReader("")},
						{Key: "last", Size: 3, Content: strings.NewReader("bye")},
					} {
						obj.Close = func() { closed++ }
						objs <- obj
					}
					close(objs)

					err = clnt.PutObjectsSnowball(context.Background(), "bucket", SnowballOptions{
						Opts:     PutObjectOptions{DisableContentSha256: true},
						InMemory: inMemory,
						Compress: compress,
						SkipErrs: skipErrs,
					}, objs)
					if left, _ := os.ReadDir(tmpDir); len(left) != 0 {
						t.Errorf("temporary files were not removed: %v", left)
					}
					if !skipErrs {
						if !errors.Is(err, errRead) {
							t.Fatalf("expected the read error, got %v", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					if want := []string{"first=hello", "empty=", "last=bye"}; !slices.Equal(got, want) {
						t.Errorf("expected entries %q, got %q", want, got)
					}
					if closed != 6 {
						t.Errorf("expected all 6 objects to be closed, got %d", closed)
					}
				})
			}
		}
	}
}

// TestCopySnowballObjectErrors verifies that an error of the temporary storage
// is not taken for an unreadable object, even if both fail.
func TestCopySnowballObjectErrors(t *testing.T) {
	errRead, errWrite := errors.New("read failure"), errors.New("write failure")
	// Returns the data together with the error.
	src := iotest.DataErrReader(io.MultiReader(strings.NewReader("he"), iotest.ErrReader(errRead)))
	if _, objErr, err := copySnowballObject(io.Discard, src); objErr != errRead || err != nil {
		t.Errorf("expected the read error only, got %v and %v", objErr, err)
	}

	src = iotest.DataErrReader(io.MultiReader(strings.NewReader("he"), iotest.ErrReader(errRead)))
	pr, pw := io.Pipe()
	pr.CloseWithError(errWrite)
	if _, objErr, err := copySnowballObject(pw, src); objErr != nil || err != errWrite {
		t.Errorf("expected the write error only, got %v and %v", objErr, err)
	}
}
