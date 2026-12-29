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
	"syscall"
)

func main() {
	ctx, stop := stopContext()
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasearchive:", err)
		os.Exit(1)
	}
}

// stopContext is cancelled by a request to stop, so the temporary directories
// are removed on the way out. With SIGPIPE caught, a closed output pipe is an
// error of the write instead of the end of the process.
func stopContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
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
	source, err = stamp(ctx, source, version)
	if err != nil {
		return err
	}
	return build(ctx, release{version: version, source: source, targets: releaseTargets(), build: goBuild}, *out, stdout)
}

// build writes the release from a temporary export of its commit.
func build(ctx context.Context, rel release, out string, stdout io.Writer) (err error) {
	dir, err := os.MkdirTemp("", "releasearchive-source-")
	if err != nil {
		return fmt.Errorf("create a temporary directory: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	rel.source, err = export(ctx, rel.source, dir)
	if err != nil {
		return err
	}
	return rel.write(ctx, out, stdout)
}
