//go:build unix

package secretscan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// The rule: a changed file whose name holds a granted value is reported, and
// the report does not repeat the name.
func TestScanReportsAValueInAFileNameWithoutTheName(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "out-"+leak)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, "f-"+leak), filepath.Join(dir, "plain"), filepath.Join(root, "both-"+leak)} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "both-"+leak), []byte(leak), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := []string{"f-" + leak, "out-" + leak + "/plain", "both-" + leak, "deleted-" + leak}
	report, err := Scanner{}.ScanFiles(context.Background(), root, paths, []secrets.ScanTarget{target(t, "token", leak)}, secrets.DefaultScanLimits())
	if err != nil {
		t.Fatal(err)
	}
	want := []secrets.ScanFinding{{Path: secrets.WithheldPath, Secret: "token"}}
	if !reflect.DeepEqual(report.Findings, want) {
		t.Errorf("findings = %v, want %v", report.Findings, want)
	}
}

func TestScanDoesNotReportTheNameOfADeletedFile(t *testing.T) {
	report, err := Scanner{}.ScanFiles(context.Background(), t.TempDir(), []string{"gone-" + leak}, []secrets.ScanTarget{target(t, "token", leak)}, secrets.DefaultScanLimits())
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 0 {
		t.Errorf("findings = %v, want none", report.Findings)
	}
}
