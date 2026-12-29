package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

// roadmap: REL1-AC13
func TestANonRedistributableLicenseFails(t *testing.T) {
	err := run(context.Background(), "testdata/refused", io.Discard)
	if err == nil {
		t.Fatal("the check passed")
	}
	for _, name := range []string{"example.com/dep", "npm package copyleft", "npm package unlicensed", "npm package electron"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s is not reported:\n%v", name, err)
		}
	}
	for _, name := range []string{"npm package fine", "npm package tool"} {
		if strings.Contains(err.Error(), name) {
			t.Errorf("%s is reported:\n%v", name, err)
		}
	}
}

// roadmap: REL1-AC13
func TestAllowedLicensesPass(t *testing.T) {
	if err := run(context.Background(), "testdata/allowed", io.Discard); err != nil {
		t.Fatal(err)
	}
}

// roadmap: REL1-AC13
func TestTheRepositorysDependenciesMayBeRedistributed(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), "../..", &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), " 0 ") {
		t.Fatalf("something was not inventoried: %s", out.String())
	}
}

// roadmap: REL1-AC13
func TestLicenseExpressionsAndTexts(t *testing.T) {
	for _, ok := range []string{"MIT", "(MIT OR GPL-2.0)", "MIT AND ISC"} {
		if err := checkExpression(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "UNLICENSED", "MIT AND GPL-2.0", "GPL-2.0 OR LGPL-2.1", "(MIT OR ISC) AND GPL-2.0", "SEE LICENSE IN LICENSE"} {
		if err := checkExpression(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	for _, bad := range []string{
		"All rights reserved.",
		"Permission is hereby granted, free of charge... also under the GNU General\nPublic License.",
		"Redistribution and use in source and binary forms, for noncommercial purposes.",
	} {
		if err := checkText(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
}
