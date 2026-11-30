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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCoreGetPart(t *testing.T) {
	var gotQuery, gotRange, gotChecksumMode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotRange = r.Header.Get("Range")
		gotChecksumMode = r.Header.Get("X-Amz-Checksum-Mode")
		w.Header().Set("ETag", `"fba9dede5f27731c9771645a39863328"`)
		w.Header().Set("Content-Range", "bytes 0-9/5242880")
		w.Header().Set("X-Amz-Multipart-Upload-Status", "IN_PROGRESS")
		w.Header().Set("X-Amz-Checksum-Crc64nvme", "hqPBPqfxpcs=")
		w.Header().Set("Content-Length", "10")
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte("0123456789"))
	}))
	defer srv.Close()

	clnt, err := New(srv.Listener.Addr().String(), &Options{Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}

	opts := GetPartOptions{Checksum: true}
	if err := opts.SetRange(0, 9); err != nil {
		t.Fatal(err)
	}
	r, info, err := Core{Client: clnt}.GetPart(context.Background(), "bucket", "object", "upload-1", 1, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	body, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	if want := "part=&partNumber=1&uploadId=upload-1"; gotQuery != want {
		t.Errorf("query %q, want %q", gotQuery, want)
	}
	if gotRange != "bytes=0-9" || gotChecksumMode != "ENABLED" {
		t.Errorf("Range %q and checksum mode %q, want bytes=0-9 and ENABLED", gotRange, gotChecksumMode)
	}
	if string(body) != "0123456789" {
		t.Errorf("body %q", body)
	}
	want := GetPartInfo{
		ETag:              "fba9dede5f27731c9771645a39863328",
		Size:              10,
		ContentRange:      "bytes 0-9/5242880",
		UploadStatus:      MultipartUploadInProgress,
		ChecksumCRC64NVME: "hqPBPqfxpcs=",
	}
	if info != want {
		t.Errorf("info %+v, want %+v", info, want)
	}
}

func TestCoreGetPartRejectsBadArguments(t *testing.T) {
	c := Core{Client: &Client{}}
	for _, tc := range []struct {
		uploadID   string
		partNumber int
	}{
		{"", 1},
		{"upload-1", 0},
		{"upload-1", 10001},
	} {
		if _, _, err := c.GetPart(context.Background(), "bucket", "object", tc.uploadID, tc.partNumber, GetPartOptions{}); err == nil {
			t.Errorf("GetPart(%q, %d) succeeded, want an error", tc.uploadID, tc.partNumber)
		}
	}
}

func TestCoreGetPartWithoutServerSupport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.Write([]byte("<ListPartsResult></ListPartsResult>"))
	}))
	defer srv.Close()

	clnt, err := New(srv.Listener.Addr().String(), &Options{Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = Core{Client: clnt}.GetPart(context.Background(), "bucket", "object", "upload-1", 1, GetPartOptions{})
	if got := ToErrorResponse(err).Code; got != "NotImplemented" {
		t.Fatalf("GetPart against a server answering ListParts: %v, want NotImplemented", err)
	}
}

func TestCoreGetPartFollowsMaxPartsCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Amz-Multipart-Upload-Status", "IN_PROGRESS")
		w.Write([]byte("x"))
	}))
	defer srv.Close()

	clnt, err := New(srv.Listener.Addr().String(), &Options{Region: "us-east-1", UploadLimits: &UploadLimits{MaxPartsCount: 20000}})
	if err != nil {
		t.Fatal(err)
	}
	c := Core{Client: clnt}
	r, _, err := c.GetPart(context.Background(), "bucket", "object", "upload-1", 15000, GetPartOptions{})
	if err != nil {
		t.Fatalf("GetPart of part 15000 with MaxPartsCount 20000: %v", err)
	}
	r.Close()
	if _, _, err := c.GetPart(context.Background(), "bucket", "object", "upload-1", 20001, GetPartOptions{}); err == nil {
		t.Fatal("GetPart of part 20001 with MaxPartsCount 20000 succeeded, want an error")
	}
}
