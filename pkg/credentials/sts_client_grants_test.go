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

package credentials

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestSTSClientGrantsDurationSeconds(t *testing.T) {
	for expiry, want := range map[int]string{0: "", 900: "900", 3600: "3600"} {
		t.Run(strconv.Itoa(expiry), func(t *testing.T) {
			var got string
			var sent bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Errorf("parse form: %v", err)
				}
				sent = r.PostForm.Has("DurationSeconds")
				got = r.PostForm.Get("DurationSeconds")
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer server.Close()

			_, _ = getClientGrantsCredentials(context.Background(), server.Client(), server.URL,
				func() (*ClientGrantsToken, error) {
					return &ClientGrantsToken{Token: "token", Expiry: expiry}, nil
				})
			if sent != (want != "") || got != want {
				t.Fatalf("DurationSeconds = %q (sent %v), want %q", got, sent, want)
			}
		})
	}
}
