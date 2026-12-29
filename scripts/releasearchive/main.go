// Command releasearchive builds the CLI release archives of one version and
// their SHA256SUMS (REL1 requirements 2 and 3). It publishes nothing.
//
// The output depends only on the commit and the Go toolchain: binaries are
// static and trimmed, the build date is the commit's, and the archives carry
// fixed times, owners and order.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "releasearchive:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("releasearchive", flag.ContinueOnError)
	tag := flags.String("version", "", "release tag, such as v0.1.0-alpha.1")
	out := flags.String("out", "dist", "output directory; it must be absent or empty")
	root := flags.String("root", ".", "repository root")
	checkOnly := flags.Bool("check-version", false, "only check the release tag")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return errors.New("unexpected argument " + flags.Arg(0))
	}
	version, err := parseTag(*tag)
	if err != nil || *checkOnly {
		return err
	}
	source, err := readSource(ctx, *root)
	if err != nil {
		return err
	}
	rel := release{version: version, source: source, targets: releaseTargets(), build: goBuild}
	return rel.write(ctx, *out, stdout)
}
