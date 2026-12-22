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
	"strings"
	"sync"
	"testing"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

// memoryRegionServer answers the first Memory API request with a JSON error
// naming region, and every later one with a cortex, recording what each
// request was signed with.
func memoryRegionServer(t *testing.T, region string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		first := len(auths) == 1
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if first {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"Code":"AuthorizationHeaderMalformed","Message":"the region is wrong","Region":"` + region + `"}`))
			return
		}
		w.Write([]byte(`{"name":"mycortex"}`))
	}))
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), auths...)
	}
}

func memoryRegionClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	clnt, err := New(srv.Listener.Addr().String(), &Options{
		Creds: credentials.NewStaticV4("minioadmin", "minioadmin", ""),
	})
	if err != nil {
		t.Fatal(err)
	}
	return clnt
}

// TestMemoryRedirectRegionPadded sends the request again for the region a
// server names with whitespace around it, signed for the region itself.
func TestMemoryRedirectRegionPadded(t *testing.T) {
	srv, requests := memoryRegionServer(t, ` \neu-central-1\t`)
	defer srv.Close()

	if _, err := memoryRegionClient(t, srv).GetCortex(context.Background(), "mycortex"); err != nil {
		t.Fatalf("GetCortex after a region redirect: %v", err)
	}
	auths := requests()
	if len(auths) < 2 {
		t.Fatalf("expected the request to be sent again, got %d request(s)", len(auths))
	}
	if !strings.Contains(auths[1], "/eu-central-1/s3/aws4_request") {
		t.Errorf("the retry was not signed for eu-central-1, its credential scope is %q", auths[1])
	}
}

// TestMemoryRedirectRegionWhitespaceOnly treats a region that is only
// whitespace as none at all, so the server's own error is returned rather
// than the request being sent again signed for nothing.
func TestMemoryRedirectRegionWhitespaceOnly(t *testing.T) {
	srv, requests := memoryRegionServer(t, `   `)
	defer srv.Close()

	_, err := memoryRegionClient(t, srv).GetCortex(context.Background(), "mycortex")
	if response := ToErrorResponse(err); response.Code != "AuthorizationHeaderMalformed" {
		t.Fatalf("expected the server's own AuthorizationHeaderMalformed, got %v", err)
	}
	if auths := requests(); len(auths) != 1 {
		t.Errorf("expected one request, a whitespace-only region names nowhere to send it again, got %d", len(auths))
	}
}
