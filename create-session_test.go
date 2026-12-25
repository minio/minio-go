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
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

// sessionModeTransport answers CreateSession with a session token which names
// the requested mode, and records the tokens of all other requests.
type sessionModeTransport struct {
	created []string
	tokens  []string
}

func (tr *sessionModeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	status, body := http.StatusNoContent, ""
	if _, ok := req.URL.Query()["session"]; ok {
		mode := req.Header.Get("x-amz-create-session-mode")
		tr.created = append(tr.created, mode)
		status, body = http.StatusOK, fmt.Sprintf(`<CreateSessionResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Credentials><AccessKeyId>key</AccessKeyId><SecretAccessKey>secret</SecretAccessKey><SessionToken>%s</SessionToken><Expiration>%s</Expiration></Credentials></CreateSessionResult>`,
			mode, time.Now().UTC().Add(5*time.Minute).Format(time.RFC3339))
	} else {
		tr.tokens = append(tr.tokens, req.Header.Get("x-amz-s3session-token"))
	}
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

// TestCreateSessionCachePerMode verifies that sessions are cached per mode, so
// that a read-only session is not used for the client's own requests.
func TestCreateSessionCachePerMode(t *testing.T) {
	tr := &sessionModeTransport{}
	clnt := newTestClient(t, credentials.NewStaticV4("k", "s", ""), tr)

	const bucket = "mybucket--use1-az4--x-s3"
	ctx := context.Background()

	// The second round is served from the cache.
	for range 2 {
		for _, mode := range []SessionMode{SessionReadOnly, SessionReadWrite} {
			cred, err := clnt.CreateSession(ctx, bucket, mode)
			if err != nil {
				t.Fatal(err)
			}
			if cred.SessionToken != string(mode) {
				t.Errorf("Expected a %s session, got %s", mode, cred.SessionToken)
			}
		}
	}

	if err := clnt.RemoveObject(ctx, bucket, "object", RemoveObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tr.tokens, ","); got != string(SessionReadWrite) {
		t.Errorf("Expected the request to use the ReadWrite session, got %q", got)
	}
	if got := strings.Join(tr.created, ","); got != "ReadOnly,ReadWrite" {
		t.Errorf("Expected one CreateSession request per mode, got %q", got)
	}
}
