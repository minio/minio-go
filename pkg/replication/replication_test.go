/*
 * MinIO Go Library for Amazon S3 Compatible Cloud Storage
 * Copyright 2020 MinIO, Inc.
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

package replication

import (
	"slices"
	"testing"
)

// Tests that an empty token in the tag string does not drop the tags after it.
func TestOptionsTagsEmptyToken(t *testing.T) {
	want := []Tag{{Key: "k1", Value: "v1"}, {Key: "k2", Value: "v2"}}
	for _, tagString := range []string{"k1=v1&k2=v2", "k1=v1&k2=v2&", "&k1=v1&k2=v2", "k1=v1&&k2=v2"} {
		got, err := Options{TagString: tagString}.Tags()
		if err != nil {
			t.Fatalf("%q: %v", tagString, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: expected %v, got %v", tagString, want, got)
		}
	}
}

// Tests replication rule addition.
func TestAddReplicationRule(t *testing.T) {
	testCases := []struct {
		cfg         Config
		opts        Options
		expectedErr string
	}{
		{ // test case :1
			cfg: Config{},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "",
		},
		{ // test case :2
			cfg: Config{},
			opts: Options{
				ID:           "",
				Prefix:       "abc/",
				RuleStatus:   "",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "rule state should be either [enable|disable]",
		},
		{ // test case :3
			cfg: Config{Rules: []Rule{{Priority: 1}}},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "1",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "priority must be unique. Replication configuration already has a rule with this priority",
		},
		{ // test case :4
			cfg: Config{},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "destination bucket needs to be in Arn format",
		},
		{ // test case :5
			cfg: Config{},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:destbucket",
			},
			expectedErr: "destination bucket needs to be in Arn format",
		},
		{ // test case :6
			cfg: Config{Role: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:targetbucket"},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "",
		},
		{ // test case :7
			cfg: Config{},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:aws:s3:::destbucket",
			},
			expectedErr: "",
		},
		{ // test case :8
			cfg: Config{
				Rules: []Rule{
					{
						ID: "xyz.id",
						Destination: Destination{
							Bucket: "arn:aws:s3:::destbucket",
						},
					},
				},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "1",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "a rule exists with this ID",
		},
	}
	for i, testCase := range testCases {
		cfg := testCase.cfg
		err := cfg.AddRule(testCase.opts)
		if err != nil && testCase.expectedErr != err.Error() {
			t.Errorf("Test %d: Expected %s, got %s", i+1, testCase.expectedErr, err)
		}
		if err == nil && testCase.expectedErr != "" {
			t.Errorf("Test %d: Expected %s, got %s", i+1, testCase.expectedErr, err)
		}
	}
}

// Tests replication rule edits.
func TestEditReplicationRule(t *testing.T) {
	testCases := []struct {
		cfg         Config
		opts        Options
		expectedErr string
	}{
		{ // test case :1 edit a rule in older config with remote ARN in destination bucket
			cfg: Config{
				Role: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
				Rules: []Rule{{
					ID:          "xyz.id",
					Priority:    1,
					Filter:      Filter{Prefix: "xyz/"},
					Destination: Destination{Bucket: "arn:aws:s3:::destbucket"},
				}},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "",
		},
		{ // test case :2 mismatched rule id
			cfg: Config{
				Role: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
				Rules: []Rule{{
					ID:          "xyz.id2",
					Priority:    1,
					Filter:      Filter{Prefix: "xyz/"},
					Destination: Destination{Bucket: "arn:aws:s3:::destbucket"},
				}},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "rule with ID xyz.id not found in replication configuration",
		},
		{ // test case :3 missing rule id
			cfg: Config{
				Role: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
				Rules: []Rule{{
					ID:          "xyz.id2",
					Priority:    1,
					Filter:      Filter{Prefix: "xyz/"},
					Destination: Destination{Bucket: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket"},
				}},
			},
			opts: Options{
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
			},
			expectedErr: "rule ID missing",
		},
		{ // test case :4 different destination bucket
			cfg: Config{
				Role: "",
				Rules: []Rule{{
					ID:          "xyz.id",
					Priority:    1,
					Filter:      Filter{Prefix: "xyz/"},
					Destination: Destination{Bucket: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket"},
				}},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:aws:s3:::differentbucket",
			},
			expectedErr: "invalid destination bucket for this rule",
		},
		{ // test case :5 invalid destination bucket arn format
			cfg: Config{
				Role: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
				Rules: []Rule{{
					ID:          "xyz.id",
					Priority:    1,
					Filter:      Filter{Prefix: "xyz/"},
					Destination: Destination{Bucket: "arn:aws:s3:::destbucket"},
				}},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:destbucket",
			},
			expectedErr: "destination bucket needs to be in Arn format",
		},

		{ // test case :6 invalid rule status
			cfg: Config{
				Rules: []Rule{{
					ID:          "xyz.id",
					Priority:    1,
					Filter:      Filter{Prefix: "xyz/"},
					Destination: Destination{Bucket: "arn:aws:s3:::destbucket"},
				}},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "xx",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:aws:s3:::destbucket",
			},
			expectedErr: "rule state should be either [enable|disable]",
		},
		{ // test case :7 another rule has same priority
			cfg: Config{
				Rules: []Rule{
					{
						ID:          "xyz.id",
						Priority:    0,
						Filter:      Filter{Prefix: "xyz/"},
						Destination: Destination{Bucket: "arn:aws:s3:::destbucket"},
					},
					{
						ID:          "xyz.id2",
						Priority:    1,
						Filter:      Filter{Prefix: "xyz/"},
						Destination: Destination{Bucket: "arn:aws:s3:::destbucket"},
					},
				},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "disable",
				Priority:     "1",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:aws:s3:::destbucket",
			},
			expectedErr: "priority must be unique. Replication configuration already has a rule with this priority",
		},
		{ // test case :8 ; edit a rule in older config
			cfg: Config{
				Role: "arn:minio:replication:eu-west-1:c5acb6ac-9918-4dc6-8534-6244ed1a611a:destbucket",
				Rules: []Rule{{
					ID:          "xyz.id",
					Priority:    1,
					Filter:      Filter{Prefix: "xyz/"},
					Destination: Destination{Bucket: "arn:aws:s3:::destbucket"},
				}},
			},
			opts: Options{
				ID:           "xyz.id",
				Prefix:       "abc/",
				RuleStatus:   "enable",
				Priority:     "3",
				TagString:    "k1=v1&k2=v2",
				StorageClass: "STANDARD",
				DestBucket:   "arn:aws:s3:::destbucket",
			},
			expectedErr: "",
		},
	}

	for i, testCase := range testCases {
		cfg := testCase.cfg
		err := cfg.EditRule(testCase.opts)
		if err != nil && testCase.expectedErr != err.Error() {
			t.Errorf("Test %d: Expected %s, got %s", i+1, testCase.expectedErr, err)
		}
		if err == nil && testCase.expectedErr != "" {
			t.Errorf("Test %d: Expected %s, got %s", i+1, testCase.expectedErr, err)
		}
	}
}

// Tests that per-target transfer stats are summed per target across nodes.
func TestReplQueueStatsTargetXferStats(t *testing.T) {
	node := func(arn1, arn2 float64) ReplQNodeStats {
		return ReplQNodeStats{
			XferStats: map[MetricName]XferStats{
				Total: {AvgRate: arn1 + arn2, CurrRate: arn1 + arn2, PeakRate: arn1 + arn2},
			},
			TgtXferStats: map[string]map[MetricName]XferStats{
				"arn1": {Total: {AvgRate: arn1, CurrRate: arn1, PeakRate: arn1}},
				"arn2": {Total: {AvgRate: arn2, CurrRate: arn2, PeakRate: arn2}},
			},
		}
	}
	stats := ReplQueueStats{Nodes: []ReplQNodeStats{node(1, 100), node(2, 200)}}.QStats()

	expected := map[string]XferStats{
		"arn1": {AvgRate: 3, CurrRate: 3, PeakRate: 2},
		"arn2": {AvgRate: 300, CurrRate: 300, PeakRate: 200},
	}
	for arn, want := range expected {
		if got := stats.TgtXferStats[arn][Total]; got != want {
			t.Errorf("%s: expected %+v, got %+v", arn, want, got)
		}
	}
	if got, want := stats.XferStats[Total], (XferStats{AvgRate: 303, CurrRate: 303, PeakRate: 202}); got != want {
		t.Errorf("cluster: expected %+v, got %+v", want, got)
	}
}

// The cluster peak of the queued and in-progress stats is the largest node
// peak, whatever the order of the nodes.
func TestReplQueueStatsPeak(t *testing.T) {
	small := QStat{Count: 3, Bytes: 300}
	large := QStat{Count: 5, Bytes: 500}
	node := func(peak QStat) ReplQNodeStats {
		return ReplQNodeStats{
			QStats:          InQueueMetric{Max: peak},
			InProgressStats: InProgressMetric{Max: peak},
		}
	}
	// Same count as large, fewer bytes: the larger bytes wins the tie.
	tie := QStat{Count: 5, Bytes: 400}
	for _, nodes := range [][]ReplQNodeStats{
		{node(small), node(large)},
		{node(large), node(small)},
		{node(tie), node(large)},
		{node(large), node(tie)},
	} {
		stats := ReplQueueStats{Nodes: nodes}.QStats()
		if stats.QStats.Max != large {
			t.Errorf("queue peak: got %+v, want %+v", stats.QStats.Max, large)
		}
		if stats.InProgressStats.Max != large {
			t.Errorf("in-progress peak: got %+v, want %+v", stats.InProgressStats.Max, large)
		}
	}
}
