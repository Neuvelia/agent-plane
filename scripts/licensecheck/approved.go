package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// approvedTexts are the license texts that have been read and found
// redistributable with Tarmind, by textHash. A text that is not here fails,
// whatever it says: a new or changed license is read by a person, who then adds
// its hash with the license it is.
var approvedTexts = map[string]string{
	"08c323783124ef61bfe5407c92aaf2a743a401593ea8d30acb2d215ee5b11777": "BSD-3-Clause, the Go authors: Go, golang.org/x/sys, golang.org/x/term",
	"f2ab7254c7d1c2079da62ed905f0b96587a403f71c0c3f81c64f776bc73907b4": "MIT and Apache-2.0, go.yaml.in/yaml/v3",
	"fcc1df11a034f4a93fab6615487ff38ab465e8b38cde4c404b61c523c120263c": "OFL-1.1, the Geist font",
	"2e7866efd4bc5b1dc06ecb79cd4086dfc802313b0e66d819b9a213b473928001": "OFL-1.1, the Geist Mono font",
}

// textHash identifies a license text independently of its line breaks and
// spacing.
func textHash(text string) string {
	sum := sha256.Sum256([]byte(normalize(text)))
	return hex.EncodeToString(sum[:])
}

func normalize(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// allowed lists the SPDX identifiers that npm packages may declare. Adding one
// is a decision: check its terms first.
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
