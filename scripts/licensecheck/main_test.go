package main

import (
	"bytes"
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureGrant = "Permission is hereby granted, free of charge, to any person obtaining a copy of this software.\n"

// fixture copies a fixture and gives it the notices of the Go that runs the test.
func fixture(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", name))); err != nil {
		t.Fatal(err)
	}
	library, err := goStandardLibrary(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	license, err := os.ReadFile(library.files[0])
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "THIRD_PARTY_NOTICES", standardLibrary+"\n"+strings.Repeat("-", 78)+"\n\n"+string(license))
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// approvedForFixtures adds the text of the allowed fixture's dependency.
func approvedForFixtures() map[string]string {
	approved := maps.Clone(approvedTexts)
	approved[textHash(fixtureGrant)] = "MIT, fixture"
	return approved
}

func checkFixture(dir string) error {
	return run(context.Background(), dir, approvedForFixtures(), io.Discard)
}

func wantRefused(t *testing.T, err error, name string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), name) {
		t.Errorf("%s is not refused: %v", name, err)
	}
}

// roadmap: REL1-AC13
func TestANonRedistributableLicenseFails(t *testing.T) {
	err := checkFixture(fixture(t, "refused"))
	for _, name := range []string{"example.com/dep", "npm package copyleft", "npm package unlicensed", "npm package electron"} {
		wantRefused(t, err, name)
	}
	for _, name := range []string{"npm package fine", "npm package tool"} {
		if err != nil && strings.Contains(err.Error(), name) {
			t.Errorf("%s is reported:\n%v", name, err)
		}
	}
}

// roadmap: REL1-AC13
func TestAllowedLicensesPass(t *testing.T) {
	if err := checkFixture(fixture(t, "allowed")); err != nil {
		t.Fatal(err)
	}
}

// A known grant with words added to it is another text.
// roadmap: REL1-AC13
func TestALicenseTextThatIsNotApprovedFails(t *testing.T) {
	for _, text := range []string{
		fixtureGrant + "You may not use it for commercial purposes.\n",
		"EUROPEAN UNION PUBLIC LICENCE v. 1.2\n",
		"",
	} {
		dir := fixture(t, "allowed")
		write(t, dir, "dep/LICENSE", text)
		wantRefused(t, checkFixture(dir), "example.com/dep")
	}
}

// roadmap: REL1-AC13
func TestALockFileWithoutElectronFails(t *testing.T) {
	dir := fixture(t, "allowed")
	write(t, dir, "desktop/package-lock.json", `{"packages": {"": {}}}`)
	wantRefused(t, checkFixture(dir), "node_modules/electron")
}

// Every font needs the license of its own family.
// roadmap: REL1-AC13
func TestAFontWithoutItsFamilysLicenseFails(t *testing.T) {
	const fonts = "desktop/src/design/fonts/"
	license, err := os.ReadFile("../../" + fonts + "LICENSE-Geist.txt")
	if err != nil {
		t.Fatal(err)
	}
	dir := fixture(t, "allowed")
	write(t, dir, fonts+"LICENSE-Geist.txt", string(license))
	write(t, dir, fonts+"geist-latin-wght-normal.woff2", "font")
	if err := checkFixture(dir); err != nil {
		t.Fatal(err)
	}
	for _, font := range []string{"other-latin-wght-normal.woff2", "geist-mono-latin-wght-normal.woff2", "geist.ttf"} {
		write(t, dir, fonts+font, "font")
		wantRefused(t, checkFixture(dir), font)
	}
}

// roadmap: REL1-AC13
func TestNoticesWithoutTheGoLicenseFail(t *testing.T) {
	dir := fixture(t, "allowed")
	write(t, dir, "THIRD_PARTY_NOTICES", "nothing\n")
	wantRefused(t, checkFixture(dir), standardLibrary)
}

// roadmap: REL1-AC13
func TestTheRepositorysDependenciesMayBeRedistributed(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), "../..", approvedTexts, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), " 0 ") {
		t.Fatalf("something was not inventoried: %s", out.String())
	}
}

// roadmap: REL1-AC13
func TestLicenseExpressions(t *testing.T) {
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
}
