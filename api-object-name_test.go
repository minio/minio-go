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
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/tags"
)

// An object call without an object name must not reach the server, where it
// would act on the bucket instead.
func TestEmptyObjectNameIsNotSent(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.String()
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCore(u.Host, &Options{
		Creds:  credentials.NewStaticV4("ak", "sk", ""),
		Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	tagSet, err := tags.NewTags(map[string]string{"k": "v"}, true)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	calls := map[string]func() error{
		"PutObjectTagging": func() error {
			return c.PutObjectTagging(ctx, "bucket", "", tagSet, PutObjectTaggingOptions{})
		},
		"GetObjectTagging": func() error {
			_, err := c.GetObjectTagging(ctx, "bucket", "", GetObjectTaggingOptions{})
			return err
		},
		"RemoveObjectTagging": func() error {
			return c.RemoveObjectTagging(ctx, "bucket", "", RemoveObjectTaggingOptions{})
		},
		"GetObjectACL": func() error {
			_, err := c.GetObjectACL(ctx, "bucket", "")
			return err
		},
		"Core.CopyObject": func() error {
			_, err := c.CopyObject(ctx, "bucket", "src", "bucket", "", nil, CopySrcOptions{}, PutObjectOptions{})
			return err
		},
		"Core.CopyObjectPart": func() error {
			_, err := c.CopyObjectPart(ctx, "bucket", "src", "bucket", "", "upload-id", 1, 0, 1, nil)
			return err
		},
		"Core.ListObjectParts": func() error {
			_, err := c.ListObjectParts(ctx, "bucket", "", "upload-id", 0, 1)
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			got = ""
			if err := call(); err == nil {
				t.Error("expected an error")
			}
			if got != "" {
				t.Errorf("unexpected request %s", got)
			}
		})
	}
}
