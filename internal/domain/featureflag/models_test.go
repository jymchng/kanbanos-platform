package featureflag

import "testing"

func TestBucketIsDeterministic(t *testing.T) {
	first := Bucket("tenant-1", "board_swimlanes")
	for i := 0; i < 10; i++ {
		if got := Bucket("tenant-1", "board_swimlanes"); got != first {
			t.Fatalf("bucket changed between calls: %d != %d", got, first)
		}
	}
	if first < 0 || first > 99 {
		t.Fatalf("bucket %d outside 0..99", first)
	}
}

func TestRolloutBoundaries(t *testing.T) {
	const tenant = "tenant-1"
	const key = "board_swimlanes"
	bucket := Bucket(tenant, key)

	cases := []struct {
		percentage int
		want       bool
	}{
		{0, false},
		{100, true},
		{bucket, false}, // bucket is 0-based: exactly `bucket` percent excludes it
		{bucket + 1, true},
	}
	for _, tc := range cases {
		flag := Flag{Key: key, Mode: ModeRollout, Percentage: tc.percentage}
		if got := flag.Enabled(tenant, false); got != tc.want {
			t.Errorf("rollout %d%% for bucket %d = %v, want %v", tc.percentage, bucket, got, tc.want)
		}
	}
}

func TestModeResolution(t *testing.T) {
	if !(Flag{Mode: ModeOn}).Enabled("t", false) {
		t.Error("on must enable")
	}
	if (Flag{Mode: ModeOff}).Enabled("t", true) {
		t.Error("off must disable")
	}
	if !(Flag{Mode: ModeDefault}).Enabled("t", true) {
		t.Error("default must inherit a true default")
	}
	if (Flag{Mode: ModeDefault}).Enabled("t", false) {
		t.Error("default must inherit a false default")
	}
}
