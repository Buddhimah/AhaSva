package main

import (
	"ahasva/internal/provision"
	"testing"
)

func TestFlagsAndSelection(t *testing.T) {
	for _, args := range [][]string{{"setup", "--cpu", "3"}, {"setup", "--timeout", "1"}, {"restore"}, {"verify", "--profile", "../a"}, {"schedule", "--full"}, {"run", "--demo"}} {
		if _, e := parse(args); e == nil {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{{"setup", "--profile", "a"}, {"restore", "--destination", "dir", "--id", "x"}, {"verify", "--full"}, {"run"}, {"schedule"}, {"reconnect"}, {"logs"}, {"status", "--items"}} {
		if _, e := parse(args); e != nil {
			t.Fatal(args, e)
		}
	}
	ps := []provision.Profile{{Name: "one"}, {Name: "two"}}
	if _, e := pick(ps, ""); e == nil {
		t.Fatal("ambiguous profile")
	}
	if p, e := pick(ps, "two"); e != nil || p.Name != "two" {
		t.Fatal(e)
	}
}
