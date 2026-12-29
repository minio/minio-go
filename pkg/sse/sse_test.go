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

package sse

import (
	"encoding/xml"
	"testing"
)

func TestBucketKeyEnabled(t *testing.T) {
	const (
		apply    = "<ApplyServerSideEncryptionByDefault><SSEAlgorithm>aws:kms</SSEAlgorithm></ApplyServerSideEncryptionByDefault>"
		enabled  = "<ServerSideEncryptionConfiguration><Rule>" + apply + "<BucketKeyEnabled>true</BucketKeyEnabled></Rule></ServerSideEncryptionConfiguration>"
		disabled = "<ServerSideEncryptionConfiguration><Rule>" + apply + "</Rule></ServerSideEncryptionConfiguration>"
	)
	for _, want := range []string{enabled, disabled} {
		var config Configuration
		if err := xml.Unmarshal([]byte(want), &config); err != nil {
			t.Fatal(err)
		}
		got, err := xml.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("expected %s, got %s", want, got)
		}
	}
}
