package server

import "testing"

func TestContainsCountry(t *testing.T) {
	if !containsCountry([]string{"US", "CA"}, "ca") {
		t.Fatal("country matching should be case-insensitive")
	}
	if containsCountry([]string{"US", "CA"}, "GB") {
		t.Fatal("country not in configured list matched")
	}
}
