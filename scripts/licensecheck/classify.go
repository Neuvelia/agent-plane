package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// allowed lists the SPDX identifiers that can be redistributed with Tarmind.
// Adding one is a decision: check its terms first.
var allowed = []string{"0BSD", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "BlueOak-1.0.0", "CC0-1.0", "ISC", "MIT", "OFL-1.1"}

// checkExpression accepts an SPDX expression of the lock file: one identifier,
// a choice (OR) with one allowed member, or a conjunction (AND) of allowed ones.
func checkExpression(expression string) error {
	plain := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(expression), "("), ")")
	isAllowed := func(id string) bool { return slices.Contains(allowed, id) }
	ok := false
	switch {
	case strings.ContainsAny(plain, "()"):
	case strings.Contains(plain, " OR ") && !strings.Contains(plain, " AND "):
		ok = slices.ContainsFunc(strings.Split(plain, " OR "), isAllowed)
	default:
		ok = !slices.ContainsFunc(strings.Split(plain, " AND "), func(id string) bool { return !isAllowed(id) })
	}
	if !ok {
		return fmt.Errorf("license %q is not allowed", expression)
	}
	return nil
}

// refusedPhrases mark terms that rule a license text out, whatever else it says.
var refusedPhrases = []string{
	"gnu general public license", "gnu lesser general public", "gnu library general public",
	"gnu affero", "mozilla public license", "eclipse public license", "common development and distribution",
	"server side public license", "business source license", "commons clause", "polyform",
	"noncommercial", "non-commercial", "all advertising materials mentioning",
}

// allowedPhrases are sentences by which an allowed license is recognized.
var allowedPhrases = []string{
	"permission is hereby granted, free of charge",       // MIT
	"redistribution and use in source and binary forms",  // BSD
	"apache license, version 2.0",                        // Apache-2.0 notice
	"apache license version 2.0",                         // Apache-2.0 text
	"permission to use, copy, modify, and/or distribute", // ISC, 0BSD
	"sil open font license",                              // OFL-1.1
}

// checkText accepts the text of a license file.
func checkText(text string) error {
	normalized := strings.ToLower(strings.Join(strings.Fields(text), " "))
	contains := func(phrase string) bool { return strings.Contains(normalized, phrase) }
	if i := slices.IndexFunc(refusedPhrases, contains); i >= 0 {
		return fmt.Errorf("the license text mentions %q", refusedPhrases[i])
	}
	if !slices.ContainsFunc(allowedPhrases, contains) {
		return errors.New("the license text is not a recognized one")
	}
	return nil
}
