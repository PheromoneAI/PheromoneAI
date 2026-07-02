package storage

import (
	"testing"
)

// Scenario: parseStorageURL 正确拆分 s3://bucket/key（key 含斜杠）。
func TestParseStorageURL(t *testing.T) {
	cases := []struct {
		raw       string
		bucket    string
		key       string
		wantError bool
	}{
		{"s3://pheromoneai-skills/skl-abc/SKILL.md", "pheromoneai-skills", "skl-abc/SKILL.md", false},
		{"s3://mybucket/file.txt", "mybucket", "file.txt", false},
		{"s3://b/k", "b", "k", false},
		{"http://b/k", "", "", true}, // wrong scheme
		{"s3://b/", "", "", true},    // empty key
		{"s3:///k", "", "", true},    // empty bucket
		{"not a url", "", "", true},
	}
	for _, tc := range cases {
		bucket, key, err := parseStorageURL(tc.raw)
		if tc.wantError {
			if err == nil {
				t.Errorf("parseStorageURL(%q) err = nil, want error", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseStorageURL(%q) err = %v, want nil", tc.raw, err)
			continue
		}
		if bucket != tc.bucket || key != tc.key {
			t.Errorf("parseStorageURL(%q) = (%q,%q), want (%q,%q)", tc.raw, bucket, key, tc.bucket, tc.key)
		}
	}
}

// Scenario: storageURL 格式化。
func TestStorageURL(t *testing.T) {
	got := storageURL("bucket", "key/with/slashes")
	if got != "s3://bucket/key/with/slashes" {
		t.Fatalf("storageURL = %q", got)
	}
}

// Scenario: parseStorageURL 与 storageURL 互逆。
func TestStorageURL_RoundTrip(t *testing.T) {
	original := storageURL("b", "k/path")
	bucket, key, err := parseStorageURL(original)
	if err != nil || bucket != "b" || key != "k/path" {
		t.Fatalf("round-trip: bucket=%q key=%q err=%v", bucket, key, err)
	}
}
