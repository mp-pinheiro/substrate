package kitver

import "testing"

func TestCompareOrdersReleases(t *testing.T) {
	ascending := []string{
		"0.4.7",
		"0.5.0-nightly.20261206",
		"0.5.0-nightly.20261215",
		"0.5.0",
		"1.0.0-rc.2",
		"1.0.0-rc.10",
		"1.0.0-rc.ten",
		"1.0.0",
		"1.1.9",
		"1.1.10",
		"1.2.0-0.20261223011729-0990b027cd07",
		"1.2.0-nightly.20261223",
		"1.2.0",
		"10.0.0",
	}
	for i, a := range ascending {
		for j, b := range ascending {
			got, err := Compare(a, b)
			if err != nil {
				t.Fatalf("Compare(%q, %q): %v", a, b, err)
			}
			if want := sign(i - j); got != want {
				t.Errorf("Compare(%q, %q) = %d, want %d", a, b, got, want)
			}
		}
	}
	if got, err := Compare("1.1.1+release", "1.1.1"); got != 0 || err != nil {
		t.Errorf("a channel suffix changed the order: %d, %v", got, err)
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

func TestCompareRefusesOtherText(t *testing.T) {
	for _, version := range []string{"", "1", "1.2", "1.2.3.4", "v1.2.3", "1.2.x", "-1.2.3", "+1.2.3", "1.2.3-", "1.2.3-a..b", "1.2.3-../../etc", "latest"} {
		if Valid(version) {
			t.Errorf("Valid(%q) = true", version)
		}
		if _, err := Compare("1.0.0", version); err == nil {
			t.Errorf("Compare accepted %q", version)
		}
	}
}
