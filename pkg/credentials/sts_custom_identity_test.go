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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func customTokenError(t *testing.T, body string) error {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(body))
	}))
	defer server.Close()

	creds, err := NewCustomTokenCredentials(server.URL, "token", "arn")
	if err != nil {
		t.Fatal(err)
	}
	_, err = creds.Get()
	return err
}

func TestCustomTokenIdentityError(t *testing.T) {
	testCases := map[string]string{
		"STS error": `<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><Error><Type></Type>` +
			`<Code>InvalidParameterValue</Code><Message>token expired</Message></Error>` +
			`<RequestId>id</RequestId></ErrorResponse>`,
		"S3 error": `<Error><Code>InvalidParameterValue</Code><Message>token expired</Message>` +
			`<RequestId>id</RequestId></Error>`,
	}
	for name, body := range testCases {
		t.Run(name, func(t *testing.T) {
			err := customTokenError(t, body)
			var errResp ErrorResponse
			if !errors.As(err, &errResp) {
				t.Fatalf("expected ErrorResponse, got %T: %v", err, err)
			}
			if errResp.STSError.Code != "InvalidParameterValue" || errResp.Error() != "token expired" ||
				errResp.RequestID != "id" {
				t.Errorf("unexpected error %+v", errResp)
			}
		})
	}

	for name, body := range map[string]string{
		"no XML":             "bad gateway",
		"no body":            "",
		"STS error, no code": `<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"></ErrorResponse>`,
		"S3 error, no code":  `<Error></Error>`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := customTokenError(t, body); err == nil || err.Error() != "400 Bad Request" {
				t.Errorf("expected HTTP status, got %v", err)
			}
		})
	}
}
