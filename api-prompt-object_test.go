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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync"
	"testing"

	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Calls that share options must not change them, nor see the prompt of each
// other.
func TestPromptObjectKeepsOptions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var args map[string]any
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			t.Error(err)
		}
		if want := r.URL.Path; "/bucket/"+fmt.Sprint(args["prompt"]) != want || args["lang"] != "en" {
			t.Errorf("%s: unexpected arguments %v", want, args)
		}
		if arns := r.URL.Query()["lambdaArn"]; !reflect.DeepEqual(arns, []string{"arn"}) {
			t.Errorf("unexpected lambdaArn %v", arns)
		}
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(u.Host, &Options{
		Creds:  credentials.NewStaticV4("ak", "sk", ""),
		Region: "us-east-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	opts := PromptObjectOptions{LambdaArn: "arn"}
	opts.AddPromptArg("lang", "en")
	opts.SetHeader("X-Custom", "value")

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// The mock server expects the object name as the prompt.
			name := fmt.Sprintf("object-%d", i)
			body, err := c.PromptObject(context.Background(), "bucket", name, name, opts)
			if err != nil {
				t.Error(err)
				return
			}
			body.Close()
		}()
	}
	wg.Wait()

	if want := map[string]any{"lang": "en"}; !reflect.DeepEqual(opts.PromptArgs, want) {
		t.Errorf("PromptArgs changed to %v", opts.PromptArgs)
	}
	if len(opts.headers) != 1 {
		t.Errorf("headers changed to %v", opts.headers)
	}
}
