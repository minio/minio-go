/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2022 MinIO, Inc.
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

package tags

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestParseTags(t *testing.T) {
	testCases := []struct {
		tags        string
		expectedErr bool
		count       int
	}{
		{
			"key1=value1&key2=value2",
			false,
			2,
		},
		{
			"store+forever=false&factory=true",
			false,
			2,
		},
		{
			" store forever =false&factory=true",
			false,
			2,
		},
		{
			"key=value=",
			false,
			1,
		},
		{
			fmt.Sprintf("%0128d=%0256d", 1, 1),
			false,
			1,
		},
		// Failure cases - https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/Using_Tags.html#tag-restrictions
		{
			"key1=value1&key1=value2",
			true,
			0,
		},
		{
			"key$=value1",
			true,
			0,
		},
		{
			"key1=value$",
			true,
			0,
		},
		{
			fmt.Sprintf("%0128d=%0257d", 1, 1),
			true,
			0,
		},
		{
			fmt.Sprintf("%0129d=%0256d", 1, 1),
			true,
			0,
		},
		{
			fmt.Sprintf("%0129d=%0257d", 1, 1),
			true,
			0,
		},
	}

	for _, testCase := range testCases {
		testCase := testCase
		t.Run(testCase.tags, func(t *testing.T) {
			tt, err := ParseObjectTags(testCase.tags)
			if !testCase.expectedErr && err != nil {
				t.Errorf("Expected success but failed with %v", err)
			}
			if testCase.expectedErr && err == nil {
				t.Error("Expected failure but found success")
			}
			if err == nil {
				if tt.Count() != testCase.count {
					t.Errorf("Expected count %d, got %d", testCase.count, tt.Count())
				} else {
					t.Logf("%s", tt)
				}
			}
		})
	}
}

func TestSetExistingKeyAtLimit(t *testing.T) {
	testCases := []struct {
		name     string
		isObject bool
		limit    int
	}{
		{"object", true, maxObjectTagCount},
		{"bucket", false, maxTagCount},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tagMap := make(map[string]string, testCase.limit)
			for i := 0; i < testCase.limit; i++ {
				tagMap[fmt.Sprintf("key%d", i)] = "value"
			}
			tt, err := NewTags(tagMap, testCase.isObject)
			if err != nil {
				t.Fatalf("Expected success but failed with %v", err)
			}
			if err = tt.Set("key0", "updated"); err != nil {
				t.Errorf("Expected updating an existing key to succeed but failed with %v", err)
			}
			if got := tt.ToMap()["key0"]; got != "updated" {
				t.Errorf("Expected value %q, got %q", "updated", got)
			}
			if tt.Count() != testCase.limit {
				t.Errorf("Expected count %d, got %d", testCase.limit, tt.Count())
			}
			if err = tt.Set("another", "value"); err == nil {
				t.Error("Expected adding a tag beyond the limit to fail but found success")
			}
		})
	}
}

func TestTagsJSON(t *testing.T) {
	// A zero Tags value has no tag set, it must encode as an empty object.
	data, err := json.Marshal(struct {
		Tags Tags `json:"tags"`
	}{})
	if err != nil {
		t.Fatalf("Expected success but failed with %v", err)
	}
	if string(data) != `{"tags":{}}` {
		t.Errorf("Expected %s, got %s", `{"tags":{}}`, data)
	}

	testCases := []struct {
		data  string
		count int
	}{
		{`{"tags":{"key1":"value1","key2":"value2"}}`, 2},
		{`{"tags":{}}`, 0},
		{`{"tags":null}`, 0},
	}

	for i, testCase := range testCases {
		t.Run(fmt.Sprintf("Test%d", i), func(t *testing.T) {
			var v struct {
				Tags Tags `json:"tags"`
			}
			if err := json.Unmarshal([]byte(testCase.data), &v); err != nil {
				t.Fatalf("Expected success but failed with %v", err)
			}
			if v.Tags.Count() != testCase.count {
				t.Errorf("Expected count %d, got %d", testCase.count, v.Tags.Count())
			}
			// Decoded tags must stay usable.
			if err := v.Tags.Set("another", "value"); err != nil {
				t.Fatalf("Expected success but failed with %v", err)
			}
			if got := v.Tags.ToMap()["another"]; got != "value" {
				t.Errorf("Expected value %q, got %q", "value", got)
			}
		})
	}
}

func BenchmarkParseTags(b *testing.B) {
	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		ParseObjectTags("key1=value1&key2=value2")
	}
}

func TestTagsJSONValidation(t *testing.T) {
	for _, data := range []string{
		`{"bad#key":"value"}`,
		`{"":"value"}`,
		`{"key":"bad#value"}`,
	} {
		var tt Tags
		if err := json.Unmarshal([]byte(data), &tt); err == nil {
			t.Errorf("Expected %s to fail validation but found success", data)
		}
	}

	// More tags than a bucket allows must be rejected, not stored.
	tagMap := make(map[string]string, maxTagCount+1)
	for i := 0; i <= maxTagCount; i++ {
		tagMap[fmt.Sprintf("key%d", i)] = "value"
	}
	data, err := json.Marshal(tagMap)
	if err != nil {
		t.Fatalf("Expected success but failed with %v", err)
	}
	var tt Tags
	if err := json.Unmarshal(data, &tt); err == nil {
		t.Error("Expected too many tags to fail validation but found success")
	}

	// Object tags keep their lower limit, and a failed decode must not
	// replace the tags that were already there.
	objectTags, err := MapToObjectTags(map[string]string{"keep": "me"})
	if err != nil {
		t.Fatalf("Expected success but failed with %v", err)
	}
	tagMap = make(map[string]string, maxObjectTagCount+1)
	for i := 0; i <= maxObjectTagCount; i++ {
		tagMap[fmt.Sprintf("key%d", i)] = "value"
	}
	data, err = json.Marshal(tagMap)
	if err != nil {
		t.Fatalf("Expected success but failed with %v", err)
	}
	if err := json.Unmarshal(data, objectTags); err == nil {
		t.Error("Expected too many object tags to fail validation but found success")
	}
	if got := objectTags.ToMap()["keep"]; got != "me" || objectTags.Count() != 1 {
		t.Errorf("Expected existing tags to survive a failed decode, got %v", objectTags.ToMap())
	}
}
