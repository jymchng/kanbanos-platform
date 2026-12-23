package featureflag

import (
	"hash/fnv"
	"testing"
)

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

func TestBucketMatchesReferenceFNV(t *testing.T) {
	for _, pair := range [][2]string{{"tenant-1", "board_swimlanes"}, {"", "flag"}, {"t", ""}, {"long-tenant-id", "long.flag.key"}} {
		h := fnv.New32a()
		_, _ = h.Write([]byte(pair[0]))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(pair[1]))
		want := int(h.Sum32() % 100)
		if got := Bucket(pair[0], pair[1]); got != want {
			t.Errorf("Bucket(%q, %q) = %d, want reference %d", pair[0], pair[1], got, want)
		}
	}
}

func TestBucketDoesNotAllocate(t *testing.T) {
	if allocs := testing.AllocsPerRun(1000, func() { _ = Bucket("tenant-1", "board_swimlanes") }); allocs != 0 {
		t.Errorf("Bucket allocates %v times per run, want 0", allocs)
	}
}
