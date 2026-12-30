package main

import (
	"strings"
	"testing"
)

func TestRegionPrefAppliesOnlyPlainWarp(t *testing.T) {
	base := func() options {
		o := defaultConnectOptions(protoWG, true, false)
		o.countries = []string{"US"}
		return o
	}
	if !regionPrefApplies(base()) {
		t.Fatal("plain wg with -country must honor the preference")
	}
	awg := base()
	awg.proto = protoAWG
	if !regionPrefApplies(awg) {
		t.Fatal("plain awg with -country must honor the preference")
	}
	noPref := base()
	noPref.countries = nil
	if regionPrefApplies(noPref) {
		t.Fatal("no preference must not be treated as one")
	}
	for name, mutate := range map[string]func(*options){
		"masque-h2": func(o *options) { o.proto = protoMASQUEH2 },
		"masque":    func(o *options) { o.proto = protoMASQUE },
		"through":   func(o *options) { o.through = "162.159.198.2:443" },
		"openvpn":   func(o *options) { o.openvpnMode = true },
		"psiphon":   func(o *options) { o.psiphonMode = true },
		"sub":       func(o *options) { o.subCarrier = true },
		"wwarp":     func(o *options) { o.proto = protoWWarp },
	} {
		o := base()
		mutate(&o)
		if regionPrefApplies(o) {
			t.Errorf("%s must not apply the WARP exit-region preference", name)
		}
	}
}

func TestExcludeNodeAppliesWithoutCountry(t *testing.T) {
	o := defaultConnectOptions(protoAWG, true, false)
	o.dropColos = []string{"DME"}
	if !warpFiltersApply(o) {
		t.Fatal("plain awg with only -exclude-node must keep the filter")
	}
	if regionPrefApplies(o) {
		t.Fatal("without -country there is no exit-region mismatch check")
	}
	o.proto = protoMASQUE
	if warpFiltersApply(o) {
		t.Fatal("MASQUE must not keep WARP node filters")
	}
}

func TestRegionMismatchResult(t *testing.T) {
	mismatch, known := regionMismatchResult([]string{"us", "SG"}, "US")
	if mismatch || !known {
		t.Fatalf("US in {us,SG}: mismatch=%v known=%v, want false,true", mismatch, known)
	}
	mismatch, known = regionMismatchResult([]string{"US", "SG"}, "de")
	if !mismatch || !known {
		t.Fatalf("DE not in {US,SG}: mismatch=%v known=%v, want true,true", mismatch, known)
	}
	// No location in the answer is "no answer", not a mismatch: stay connected.
	if mismatch, known = regionMismatchResult([]string{"US"}, ""); mismatch || known {
		t.Fatalf("empty node ISO: mismatch=%v known=%v, want false,false", mismatch, known)
	}
	if mismatch, known = regionMismatchResult(nil, "US"); mismatch || known {
		t.Fatalf("no preference: mismatch=%v known=%v, want false,false", mismatch, known)
	}
}

func TestStateRegionMismatchUsesPersistedPreference(t *testing.T) {
	st := clientState{Proto: protoWG, ExitCountries: "US,SG"}
	if !stateRegionMismatch(st, "JP") {
		t.Fatal("JP should mismatch a US,SG preference")
	}
	if stateRegionMismatch(st, "SG") {
		t.Fatal("SG matches the preference")
	}
	if stateRegionMismatch(st, "") {
		t.Fatal("no probe location must not count as a mismatch")
	}
	if stateRegionMismatch(clientState{Proto: protoWG}, "JP") {
		t.Fatal("no persisted preference must never mismatch")
	}
	ovpn := clientState{Proto: protoWG, ExitCountries: "US", OpenVPNMode: true}
	if stateRegionMismatch(ovpn, "JP") {
		t.Fatal("OpenVPN exits have their own region option; WARP preference must not act")
	}
}

func TestFilterKeySuffixSeparatesFilteredScans(t *testing.T) {
	base := defaultConnectOptions(protoWG, true, false)
	if got := scanKeyFor(base); got != protoWG {
		t.Fatalf("unfiltered scan key = %q, want plain proto", got)
	}
	filtered := base
	filtered.countries = []string{"us", "SG"}
	key := scanKeyFor(filtered)
	if key == scanKeyFor(base) {
		t.Fatal("filtered and unfiltered scans must not share a cache key")
	}
	// Order/case must not mint a second key for the same preference.
	other := base
	other.countries = []string{"SG", "US"}
	if scanKeyFor(other) != key {
		t.Fatalf("equivalent preference got different keys: %q vs %q", scanKeyFor(other), key)
	}
	diff := base
	diff.countries = []string{"JP"}
	if scanKeyFor(diff) == key {
		t.Fatal("different preferences must not share a cache key")
	}
	// A chain keeps its wwarp identity but still separates filtered variants.
	chain := filtered
	chain.through = "162.159.198.2:443"
	if got := scanKeyFor(chain); !strings.HasPrefix(got, protoWWarp) || got == protoWWarp {
		t.Fatalf("chained filtered key = %q, want wwarp + suffix", got)
	}
}

func TestRegionNoMatchErrorNamesFilters(t *testing.T) {
	o := defaultConnectOptions(protoWG, true, false)
	o.countries = []string{"jp"}
	err := &regionNoMatchError{working: 12, desc: regionFilterLabel(o)}
	msg := err.Error()
	for _, want := range []string{"12", "JP"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message %q missing %q", msg, want)
		}
	}
}

func TestSplitCountryListDropsMalformed(t *testing.T) {
	got := splitCountryList("us, 1X, jp ,, USA,  sg")
	want := []string{"US", "JP", "SG"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if splitCountryList("") != nil {
		t.Fatal("empty list must map to nil")
	}
}
