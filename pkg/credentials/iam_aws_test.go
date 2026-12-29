//go:build !windows

/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2017 MinIO, Inc.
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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const credsRespTmpl = `{
  "Code": "Success",
  "Type": "AWS-HMAC",
  "AccessKeyId" : "accessKey",
  "SecretAccessKey" : "secret",
  "Token" : "token",
  "Expiration" : "%s",
  "LastUpdated" : "2009-11-23T0:00:00Z"
}`

const credsFailRespTmpl = `{
  "Code": "ErrorCode",
  "Message": "ErrorMsg",
  "LastUpdated": "2009-11-23T0:00:00Z"
}`

const credsRespEcsTaskTmpl = `{
	"AccessKeyId" : "accessKey",
	"SecretAccessKey" : "secret",
	"Token" : "token",
	"Expiration" : "%s"
}`

func initTestFailServer() *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Not allowed", http.StatusBadRequest)
	}))
	return server
}

func initTestServerNoRoles() *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(""))
	}))
	return server
}

// Instance Metadata Service with V1 disabled.
func initIMDSv2Server(expireOn string, failAssume bool) *httptest.Server {
	imdsToken := "IMDSTokenabc123=="
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Println(r.URL.Path)
		fmt.Println(r.Method)
		if r.URL.Path == "/latest/api/token" && r.Method == "PUT" {
			ttlHeader := r.Header.Get("X-aws-ec2-metadata-token-ttl-seconds")
			ttl, err := strconv.ParseInt(ttlHeader, 10, 32)
			if err != nil || ttl < 0 || ttl > 21600 {
				http.Error(w, "", http.StatusBadRequest)
				return
			}
			w.Header().Set("X-Aws-Ec2-Metadata-Token-Ttl-Seconds", ttlHeader)
			w.Write([]byte(imdsToken))
			return
		}
		token := r.Header.Get("X-aws-ec2-metadata-token")
		if token != imdsToken {
			http.Error(w, r.URL.Path, http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/latest/meta-data/iam/security-credentials/":
			fmt.Fprintln(w, "RoleName")
		case "/latest/meta-data/iam/security-credentials/RoleName":
			if failAssume {
				fmt.Fprint(w, credsFailRespTmpl)
			} else {
				fmt.Fprintf(w, credsRespTmpl, expireOn)
			}
		default:
			http.Error(w, "bad request", http.StatusBadRequest)
		}
	}))
	return server
}

func initEcsTaskTestServer(expireOn string) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, credsRespEcsTaskTmpl, expireOn)
	}))

	return server
}

func initStsTestServer(expireOn string) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		required := []string{"RoleArn", "RoleSessionName", "WebIdentityToken", "Version"}
		for _, field := range required {
			if _, ok := r.Form[field]; !ok {
				http.Error(w, fmt.Sprintf("%s missing", field), http.StatusBadRequest)
				return
			}
		}

		fmt.Fprintf(w, credsRespStsImpl, expireOn)
	}))

	return server
}

func TestIAMMalformedEndpoint(t *testing.T) {
	creds := NewIAM("%%%%")
	_, err := creds.GetWithContext(defaultCredContext)
	if err == nil {
		t.Fatal("Unexpected should fail here")
	}
}

func TestIAMFailServer(t *testing.T) {
	server := initTestFailServer()
	defer server.Close()

	creds := NewIAM(server.URL)

	_, err := creds.GetWithContext(defaultCredContext)
	if err == nil {
		t.Fatal("Unexpected should fail here")
	}
	if err.Error() != "400 Bad Request" {
		t.Fatalf("Expected '400 Bad Request', got %s", err)
	}
}

func TestIAMNoRoles(t *testing.T) {
	server := initTestServerNoRoles()
	defer server.Close()

	creds := NewIAM(server.URL)
	_, err := creds.GetWithContext(defaultCredContext)
	if err == nil {
		t.Fatal("Unexpected should fail here")
	}
	if err.Error() != "No IAM roles attached to this EC2 service" {
		t.Fatalf("Expected 'No IAM roles attached to this EC2 service', got %s", err)
	}
}

func TestIAM(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	defer server.Close()

	p := &IAM{
		Endpoint: server.URL,
	}

	creds, err := p.RetrieveWithCredContext(defaultCredContext)
	if err != nil {
		t.Fatal(err)
	}

	if creds.AccessKeyID != "accessKey" {
		t.Errorf("Expected \"accessKey\", got %s", creds.AccessKeyID)
	}

	if creds.SecretAccessKey != "secret" {
		t.Errorf("Expected \"secret\", got %s", creds.SecretAccessKey)
	}

	if creds.SessionToken != "token" {
		t.Errorf("Expected \"token\", got %s", creds.SessionToken)
	}

	if !p.IsExpired() {
		t.Error("Expected creds to be expired.")
	}
}

func TestIAMIMDSEndpoint(t *testing.T) {
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "")

	server := initIMDSv2Server("2099-01-01T00:00:00Z", false)
	defer server.Close()

	for _, tc := range []struct {
		name     string
		endpoint string
		env      string
	}{
		{name: "environment", env: server.URL},
		{name: "environment with trailing slash", env: server.URL + "/"},
		{name: "explicit endpoint wins", endpoint: server.URL, env: "http://other.example.com"},
		{name: "explicit endpoint with trailing slash", endpoint: server.URL + "/", env: "http://other.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT", tc.env)
			creds, err := NewIAM(tc.endpoint).GetWithContext(localOnlyClient())
			if err != nil {
				t.Fatal(err)
			}
			if creds.AccessKeyID != "accessKey" {
				t.Errorf("Expected accessKey, got %q", creds.AccessKeyID)
			}
		})
	}
}

func TestIAMFailAssume(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", true)
	defer server.Close()

	p := &IAM{
		Endpoint: server.URL,
	}

	_, err := p.RetrieveWithCredContext(defaultCredContext)
	if err == nil {
		t.Fatal("Unexpected success, should fail")
	}
	if err.Error() != "ErrorMsg" {
		t.Errorf("Expected \"ErrorMsg\", got %s", err)
	}
}

func TestIAMIsExpired(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	defer server.Close()

	p := &IAM{
		Endpoint: server.URL,
	}
	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 15, 21, 26, 0, 0, time.UTC)
	}

	if !p.IsExpired() {
		t.Error("Expected creds to be expired before retrieve.")
	}

	_, err := p.RetrieveWithCredContext(defaultCredContext)
	if err != nil {
		t.Fatal(err)
	}

	if p.IsExpired() {
		t.Error("Expected creds to not be expired after retrieve.")
	}

	p.CurrentTime = func() time.Time {
		return time.Date(3014, 12, 15, 21, 26, 0, 0, time.UTC)
	}

	if !p.IsExpired() {
		t.Error("Expected creds to be expired when curren time has changed")
	}
}

func TestEcsTask(t *testing.T) {
	server := initEcsTaskTestServer("2014-12-16T01:51:37Z")
	defer server.Close()
	p := &IAM{
		Endpoint: server.URL,
	}
	// Reach the ECS arm regardless of the ambient environment: a web
	// identity token file takes precedence over the container relative URI.
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "/v2/credentials?id=task_credential_id")
	creds, err := p.RetrieveWithCredContext(defaultCredContext)
	os.Unsetenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI")
	if err != nil {
		t.Errorf("Unexpected failure %s", err)
	}
	if creds.AccessKeyID != "accessKey" {
		t.Errorf("Expected \"accessKey\", got %s", creds.AccessKeyID)
	}

	if creds.SecretAccessKey != "secret" {
		t.Errorf("Expected \"secret\", got %s", creds.SecretAccessKey)
	}

	if creds.SessionToken != "token" {
		t.Errorf("Expected \"token\", got %s", creds.SessionToken)
	}

	if !p.IsExpired() {
		t.Error("Expected creds to be expired.")
	}
}

func TestEcsTaskFullURI(t *testing.T) {
	imds := initTestFailServer()
	defer imds.Close()
	t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT", imds.URL)

	server := initEcsTaskTestServer("2014-12-16T01:51:37Z")
	defer server.Close()
	p := &IAM{}
	// Use the ECS full URI even when web identity, ECS relative URI or
	// EKS pod identity is configured in the environment.
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI",
		fmt.Sprintf("%s%s", server.URL, "/v2/credentials?id=task_credential_id"))
	creds, err := p.RetrieveWithCredContext(defaultCredContext)
	os.Unsetenv("AWS_CONTAINER_CREDENTIALS_FULL_URI")
	if err != nil {
		t.Errorf("Unexpected failure %s", err)
	}
	if creds.AccessKeyID != "accessKey" {
		t.Errorf("Expected \"accessKey\", got %s", creds.AccessKeyID)
	}

	if creds.SecretAccessKey != "secret" {
		t.Errorf("Expected \"secret\", got %s", creds.SecretAccessKey)
	}

	if creds.SessionToken != "token" {
		t.Errorf("Expected \"token\", got %s", creds.SessionToken)
	}

	if !p.IsExpired() {
		t.Error("Expected creds to be expired.")
	}
}

func TestEcsTaskFullURIContainerToken(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		fmt.Fprintf(w, credsRespEcsTaskTmpl, "2014-12-16T01:51:37Z")
	}))
	defer server.Close()

	// Clear ambient credentials before configuring each case.
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN", "")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "")

	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("file-token"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("token file", func(t *testing.T) {
		p := &IAM{}
		p.Container.CredentialsFullURI = server.URL
		p.Container.AuthorizationTokenFile = tokenFile
		if _, err := p.RetrieveWithCredContext(defaultCredContext); err != nil {
			t.Fatalf("Unexpected failure %s", err)
		}
		if gotAuth != "file-token" {
			t.Errorf("Expected Authorization \"file-token\", got %q", gotAuth)
		}
	})

	t.Run("static token", func(t *testing.T) {
		p := &IAM{}
		p.Container.CredentialsFullURI = server.URL
		p.Container.AuthorizationToken = "static-token"
		if _, err := p.RetrieveWithCredContext(defaultCredContext); err != nil {
			t.Fatalf("Unexpected failure %s", err)
		}
		if gotAuth != "static-token" {
			t.Errorf("Expected Authorization \"static-token\", got %q", gotAuth)
		}
	})

	t.Run("EKS pod identity ignores the metadata endpoint", func(t *testing.T) {
		gotAuth = ""
		imds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("unexpected request to the EC2 metadata endpoint")
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer imds.Close()
		t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT", imds.URL)
		t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", server.URL)
		t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", tokenFile)

		if _, err := NewIAM("").GetWithContext(localOnlyClient()); err != nil {
			t.Fatal(err)
		}
		if gotAuth != "file-token" {
			t.Errorf("Expected Authorization \"file-token\", got %q", gotAuth)
		}
	})
}

func TestSts(t *testing.T) {
	server := initStsTestServer("2014-12-16T01:51:37Z")
	defer server.Close()
	p := &IAM{
		Endpoint: server.URL,
	}

	f, err := os.CreateTemp(t.TempDir(), "minio-go")
	if err != nil {
		t.Errorf("Unexpected failure %s", err)
	}
	defer os.Remove(f.Name())
	f.Write([]byte("token"))
	f.Close()

	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", f.Name())
	t.Setenv("AWS_ROLE_ARN", "arn:aws:sts::123456789012:assumed-role/FederatedWebIdentityRole/app1")
	creds, err := p.RetrieveWithCredContext(defaultCredContext)
	os.Unsetenv("AWS_WEB_IDENTITY_TOKEN_FILE")
	os.Unsetenv("AWS_ROLE_ARN")
	if err != nil {
		t.Errorf("Unexpected failure %s", err)
	}
	if creds.AccessKeyID != "accessKey" {
		t.Errorf("Expected \"accessKey\", got %s", creds.AccessKeyID)
	}

	if creds.SecretAccessKey != "secret" {
		t.Errorf("Expected \"secret\", got %s", creds.SecretAccessKey)
	}

	if creds.SessionToken != "token" {
		t.Errorf("Expected \"token\", got %s", creds.SessionToken)
	}

	if !p.IsExpired() {
		t.Error("Expected creds to be expired.")
	}
}

func TestStsCn(t *testing.T) {
	server := initStsTestServer("2014-12-16T01:51:37Z")
	defer server.Close()
	p := &IAM{
		Endpoint: server.URL,
	}

	f, err := os.CreateTemp(t.TempDir(), "minio-go")
	if err != nil {
		t.Errorf("Unexpected failure %s", err)
	}
	defer os.Remove(f.Name())
	f.Write([]byte("token"))
	f.Close()

	t.Setenv("AWS_REGION", "cn-northwest-1")
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", f.Name())
	t.Setenv("AWS_ROLE_ARN", "arn:aws:sts::123456789012:assumed-role/FederatedWebIdentityRole/app1")
	creds, err := p.RetrieveWithCredContext(defaultCredContext)
	os.Unsetenv("AWS_WEB_IDENTITY_TOKEN_FILE")
	os.Unsetenv("AWS_ROLE_ARN")
	if err != nil {
		t.Errorf("Unexpected failure %s", err)
	}
	if creds.AccessKeyID != "accessKey" {
		t.Errorf("Expected \"accessKey\", got %s", creds.AccessKeyID)
	}

	if creds.SecretAccessKey != "secret" {
		t.Errorf("Expected \"secret\", got %s", creds.SecretAccessKey)
	}

	if creds.SessionToken != "token" {
		t.Errorf("Expected \"token\", got %s", creds.SessionToken)
	}

	if !p.IsExpired() {
		t.Error("Expected creds to be expired.")
	}
}

func TestIMDSv1Blocked(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	p := &IAM{
		Endpoint: server.URL,
	}
	_, err := p.RetrieveWithCredContext(defaultCredContext)
	if err != nil {
		t.Errorf("Unexpected IMDSv2 failure %s", err)
	}
}

func TestIAMCustomExpiryWindow(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	defer server.Close()

	p := &IAM{
		Endpoint:     server.URL,
		ExpiryWindow: 5 * time.Minute,
	}
	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 15, 21, 0, 0, 0, time.UTC)
	}

	creds, err := p.RetrieveWithCredContext(defaultCredContext)
	if err != nil {
		t.Fatal(err)
	}
	if creds.AccessKeyID != "accessKey" {
		t.Errorf("Expected \"accessKey\", got %s", creds.AccessKeyID)
	}

	// Expiration (2014-12-16T01:51:37Z) minus the 5 minute window.
	expectedExpiry := time.Date(2014, 12, 16, 1, 46, 37, 0, time.UTC)
	if !p.expiration.Equal(expectedExpiry) {
		t.Errorf("Expected expiration %v, got %v", expectedExpiry, p.expiration)
	}

	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 16, 1, 46, 0, 0, time.UTC)
	}
	if p.IsExpired() {
		t.Error("Expected creds to not be expired just before the window.")
	}

	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 16, 1, 47, 0, 0, time.UTC)
	}
	if !p.IsExpired() {
		t.Error("Expected creds to be expired inside the window.")
	}
}

func TestIAMZeroExpiryWindowKeepsDefault(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	defer server.Close()

	p := &IAM{
		Endpoint: server.URL,
	}
	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 15, 21, 0, 0, 0, time.UTC)
	}

	if _, err := p.RetrieveWithCredContext(defaultCredContext); err != nil {
		t.Fatal(err)
	}

	// The default 80% rule refreshes before the actual expiration.
	originalExpiration := time.Date(2014, 12, 16, 1, 51, 37, 0, time.UTC)
	if !p.expiration.Before(originalExpiration) {
		t.Errorf("Expected expiration before %v with the default window, got %v", originalExpiration, p.expiration)
	}
	if p.IsExpired() {
		t.Error("Expected creds to not be expired right after retrieval.")
	}
	if p.ExpiryWindow != 0 {
		t.Errorf("Expected ExpiryWindow to stay 0 after retrieval, got %v", p.ExpiryWindow)
	}
}

func TestIAMExpiryWindowExceedsLifetime(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	defer server.Close()

	p := &IAM{
		Endpoint:     server.URL,
		ExpiryWindow: 10 * time.Hour,
	}
	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 15, 21, 0, 0, 0, time.UTC)
	}

	if _, err := p.RetrieveWithCredContext(defaultCredContext); err != nil {
		t.Fatal(err)
	}

	// A window that exceeds the credential lifetime expires the
	// credentials immediately, forcing a refresh on every retrieval.
	if !p.IsExpired() {
		t.Error("Expected creds to be expired when the window exceeds the credential lifetime.")
	}
}

func TestIAMExplicitDefaultExpiryWindow(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	defer server.Close()

	p := &IAM{
		Endpoint:     server.URL,
		ExpiryWindow: DefaultExpiryWindow,
	}
	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 15, 21, 0, 0, 0, time.UTC)
	}

	if _, err := p.RetrieveWithCredContext(defaultCredContext); err != nil {
		t.Fatal(err)
	}

	originalExpiration := time.Date(2014, 12, 16, 1, 51, 37, 0, time.UTC)
	if !p.expiration.Before(originalExpiration) {
		t.Errorf("Expected expiration before %v with the default window, got %v", originalExpiration, p.expiration)
	}
	if p.IsExpired() {
		t.Error("Expected creds to not be expired right after retrieval.")
	}
}

func TestIAMNegativeExpiryWindowBehavesLikeDefault(t *testing.T) {
	server := initIMDSv2Server("2014-12-16T01:51:37Z", false)
	defer server.Close()

	currentTime := func() time.Time {
		return time.Date(2014, 12, 15, 21, 0, 0, 0, time.UTC)
	}

	def := &IAM{Endpoint: server.URL}
	def.CurrentTime = currentTime
	if _, err := def.RetrieveWithCredContext(defaultCredContext); err != nil {
		t.Fatal(err)
	}

	neg := &IAM{
		Endpoint:     server.URL,
		ExpiryWindow: -5 * time.Minute,
	}
	neg.CurrentTime = currentTime
	if _, err := neg.RetrieveWithCredContext(defaultCredContext); err != nil {
		t.Fatal(err)
	}

	if !neg.expiration.Equal(def.expiration) {
		t.Errorf("Expected a negative window to produce the default expiration %v, got %v", def.expiration, neg.expiration)
	}
}

func TestIAMCustomExpiryWindowWebIdentity(t *testing.T) {
	server := initStsTestServer("2014-12-16T01:51:37Z")
	defer server.Close()

	p := &IAM{
		Endpoint:     server.URL,
		ExpiryWindow: 5 * time.Minute,
	}
	p.CurrentTime = func() time.Time {
		return time.Date(2014, 12, 15, 21, 0, 0, 0, time.UTC)
	}

	f, err := os.CreateTemp(t.TempDir(), "minio-go")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("token")); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", f.Name())
	t.Setenv("AWS_ROLE_ARN", "arn:aws:sts::123456789012:assumed-role/FederatedWebIdentityRole/app1")
	creds, err := p.RetrieveWithCredContext(defaultCredContext)
	if err != nil {
		t.Fatal(err)
	}
	if creds.AccessKeyID != "accessKey" {
		t.Errorf("Expected \"accessKey\", got %s", creds.AccessKeyID)
	}

	// The window applies to the raw credential expiration
	// (2014-12-16T01:51:37Z) exactly once, not to the inner provider's
	// already-reduced expiration.
	expectedExpiry := time.Date(2014, 12, 16, 1, 46, 37, 0, time.UTC)
	if !p.expiration.Equal(expectedExpiry) {
		t.Errorf("Expected expiration %v, got %v", expectedExpiry, p.expiration)
	}
}

// TestEcsTaskCallerContextCancel verifies that the caller context carried by
// CredContext cancels an in-flight ECS task credentials request.
func TestEcsTaskCallerContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, requestArrived := newCancelProbeServer(t, cancel)

	// Reach the ECS arm regardless of the ambient environment: a web
	// identity token file takes precedence over the container relative URI.
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "/v2/credentials?id=task_credential_id")

	p := &IAM{Endpoint: server.URL}
	err := retrieveWithin(t, "the ECS credentials retrieval", func() error {
		_, err := p.RetrieveWithCredContext(&CredContext{Client: server.Client(), Context: ctx})
		return err
	})
	requireRequestArrived(t, requestArrived, "the ECS credentials request")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Expected context.Canceled, got %v", err)
	}
}

// TestIAMCallerContextCanceled verifies that an already-canceled caller
// context aborts the EC2/IMDS credentials flow promptly instead of running
// the metadata requests to completion.
func TestIAMCallerContextCanceled(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()

	// Reach the IMDS arm regardless of the ambient environment.
	t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "")
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	p := &IAM{Endpoint: server.URL}
	_, err := p.RetrieveWithCredContext(&CredContext{Client: server.Client(), Context: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Expected context.Canceled, got %v", err)
	}
	// The token-fetch detail pins that the dead-caller guard produced the
	// error, not the IMDSv1 fallback failing on the same canceled context.
	if !strings.Contains(err.Error(), "imds token fetch") {
		t.Fatalf("Expected the dead-caller guard's error with token-fetch detail, got %v", err)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("Expected no metadata requests with a canceled caller context, got %d", n)
	}
}
