package main

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// A Shell node that returns its secret in a JSON output: the run result
// withholds the value, and no file of the store and no response holds it.
// The Agent progress half of the criterion is proven with Agent grants
// (F3.8-AC7).
//
// roadmap: F3.8-AC1
func TestASecretInAJSONOutputIsWithheldEverywhere(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	t.Setenv(deliveryEnvName, deliveryValue)
	node := "  leaker:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'printf \"{\\\"token\\\":\\\"%s\\\"}\" \"$GH_TOKEN\"'], stdout_json: true, secret_env: {GH_TOKEN: tok}}\n" +
		"    outputs: {json: {type: json, required: true}}\n"
	text := strings.Replace(secretGraphText(node), "outputs: {}\n", "outputs:\n  said: {from: leaker.outputs.json}\n", 1)
	path := writeGraph(t, text)
	store := t.TempDir()
	exit, out, errOut := cli(t, "run", path, "--store-dir", store, "--json", "--record-values")
	if exit != 0 || !strings.Contains(out, `"redacted":true`) || !strings.Contains(out, `"value":null`) {
		t.Fatalf("exit=%d %s %s", exit, out, errOut)
	}
	testenv.AssertNoSecretText(t, "CLI output", out+errOut, deliveryValue)
	testenv.AssertNoSecretBytes(t, store, deliveryValue)
	s := startServe(t, "--record-values")
	_, bodies := startSecretRun(t, s, path)
	for _, body := range bodies {
		testenv.AssertNoSecretText(t, "API response", body, deliveryValue)
	}
	s.closeStdin()
	<-s.exit
	testenv.AssertNoSecretBytes(t, s.dir, deliveryValue)
}
