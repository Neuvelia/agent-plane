package main

import (
	"os"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
)

// A confined Shell launch starts this binary again as its helper; without this
// call it would run the tests once more instead.
func TestMain(m *testing.M) {
	confine.RunHelper()
	os.Exit(m.Run())
}
