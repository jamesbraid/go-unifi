package probe

import (
	"slices"
	"testing"
)

// The patterns below are networkconf's own, as the controller ships them.
const (
	ipv4Pattern = `^(([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])\.){3}([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])$|^$`
	macPattern  = `(^$|^([0-9A-Fa-f]{2}:){5}([0-9A-Fa-f]{2})$)`
	domain      = `(?=^.{3,253}$)(^((?!-)[a-zA-Z0-9-]{1,63}(?<!-)\.)+[a-zA-Z]{2,63}$)|^$|[a-zA-Z0-9-]{1,63}`
	mtuPattern  = `^(6[89]|[7-9][0-9]|[1-9][0-9]{2,3}|[1-5][0-9]{4}|6[0-4][0-9]{3}|65[0-4][0-9]{2}|655[0-2][0-9]|6553[0-6])$`
)

func TestAlternatives(t *testing.T) {
	for pattern, want := range map[string][]string{
		"true|false":                     {"true", "false"},
		"^true|false$":                   {"true", "false"},
		"2|5|14|15":                      {"2", "5", "14", "15"},
		"WAN[2-9]?|WAN_LTE_FAILOVER":     nil,
		"disabled|dhcp|map-e,hubspoke":   {"disabled", "dhcp", "map-e,hubspoke"},
		"Open|Enhanced Open|WEP":         {"Open", "Enhanced Open", "WEP"},
		"[0-7]|^$":                       nil,
		"^$":                             nil,
		"auto|aes-128-cmac|bip-gmac-256": {"auto", "aes-128-cmac", "bip-gmac-256"},
	} {
		got, ok := Alternatives(pattern)
		if ok != (want != nil) || !slices.Equal(got, want) {
			t.Errorf("Alternatives(%q) = %v, %v; want %v", pattern, got, ok, want)
		}
	}
}

func TestSplitAlternativesRespectsGroupsAndClasses(t *testing.T) {
	got := SplitAlternatives(`(a|b)|[|x]|c\|d`)
	if want := []string{"(a|b)", "[|x]", `c\|d`}; !slices.Equal(got, want) {
		t.Errorf("SplitAlternatives = %q, want %q", got, want)
	}
}

func TestSample(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		variant int
		want    string
	}{
		{ipv4Pattern, 0, "1.1.1.1"},
		{ipv4Pattern, 1, "2.2.2.2"},
		{macPattern, 0, "aa:aa:aa:aa:aa:aa"},
		// The lookaround alternative is skipped and the empty one passed
		// over, leaving the plain label.
		{domain, 0, "a"},
		{mtuPattern, 0, "68"},
		{"LAN[2-8]?", 0, "LAN"},
		{`[\d]+`, 1, "2"},
		{`[^"' ]+|^$`, 0, "a"},
		{"[1-4]", 1, "2"},
		{".{1,256}", 0, "a"},
		{"^.{0,128}$", 0, "a"},
		{"^[A-Fa-f0-9:]{0,45}$", 1, "b"},
	} {
		got, err := Sample(tc.pattern, tc.variant)
		if err != nil || got != tc.want {
			t.Errorf("Sample(%q, %d) = %q, %v; want %q", tc.pattern, tc.variant, got, err, tc.want)
		}
	}
}

func TestSampleRefusesWhatItCannotRead(t *testing.T) {
	for _, pattern := range []string{"^$", `(?=^.{3}$)x+`} {
		if got, err := Sample(pattern, 0); err == nil {
			t.Errorf("Sample(%q) = %q, want an error", pattern, got)
		}
	}
}

func TestInvalidString(t *testing.T) {
	for pattern, want := range map[string]string{
		"auto|manual":     "!!invalid!!",
		ipv4Pattern:       "!!invalid!!",
		`[^ ]+|^$`:        "not a valid value!",
		"":                "",
		`.*`:              "",
		domain:            "", // lookaround Go cannot read
		`[a-z !]+`:        "",
		`[\d\w-]+|^$`:     "!!invalid!!",
		"disabled|dhcpv6": "!!invalid!!",
	} {
		got, why := InvalidString(pattern)
		if got != want || (got == "") == (why == "") {
			t.Errorf("InvalidString(%q) = %q, %q; want %q", pattern, got, why, want)
		}
		if got != "" {
			if m, _ := Matches(pattern, got); m {
				t.Errorf("InvalidString(%q) = %q, which the pattern accepts", pattern, got)
			}
		}
	}
}

func TestInvalidInteger(t *testing.T) {
	const offset = `^0$|^-?([1-9]([0-9]{1,3})?|[1-7][0-9]{4}|[8][0-5][0-9]{3}|86[0-3][0-9]{2}|86400)$`
	for _, tc := range []struct {
		pattern string
		valid   int64
		want    int64
		ok      bool
	}{
		{`[\d]+`, 1, -1, true},
		{mtuPattern, 68, -1, true},
		{"2|5|14|15", 2, -1, true},
		{offset, 1, 86401, true},
		{`-?[0-9]+`, 1, 0, false},
		{"", 1, 0, false},
	} {
		got, why := InvalidInteger(tc.pattern, tc.valid)
		if (why == "") != tc.ok || got != tc.want {
			t.Errorf("InvalidInteger(%q, %d) = %d, %q; want %d", tc.pattern, tc.valid, got, why, tc.want)
		}
	}
}
