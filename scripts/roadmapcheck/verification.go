package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// verificationPath is the desktop's real-CLI verification badge source
// (F2.14 requirement 12). Its adapter ids are compared with the engine's
// adapter table by cmd/agentplane's TestAgentVerificationCoversTheAdapterTable;
// this rule compares its met flags with the registry.
const verificationPath = "desktop/src/agentVerification.json"

// verificationFile is version 1 of agentVerification.json: adapter id to the
// registry entry that proves the real CLI was run.
type verificationFile struct {
	Version  int                          `json:"version"`
	Adapters map[string]verificationEntry `json:"adapters"`
}

// verificationEntry names exactly one proof: a criterion (an adapter's AC10,
// met when its status is met) or, for an adapter whose real smoke predates
// such criteria, a feature (verified_by, met when the feature is done).
type verificationEntry struct {
	Criterion  string `json:"criterion"`
	VerifiedBy string `json:"verified_by"`
	Met        *bool  `json:"met"`
}

// checkVerification reports every entry of agentVerification.json whose met
// flag disagrees with the registry or whose proof is not registered. Only a
// repository without desktop/src (the test fixtures) has nothing to check; in
// the real repository a deleted file is an error.
func (c *checker) checkVerification(reg registry) {
	if !c.hasDesktopSources() {
		return
	}
	file, err := c.loadVerification()
	if errors.Is(err, os.ErrNotExist) {
		c.out.errorf(verificationPath, "missing: restore the badge source of F2.14 requirement 12 (one entry per adapter id)")
		return
	}
	if err != nil {
		c.out.errorf(verificationPath, "%v", err)
		return
	}
	statuses := statusByCriterion(reg)
	ids := make([]string, 0, len(file.Adapters))
	for id := range file.Adapters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c.checkVerificationEntry(verificationPath+" "+id, file.Adapters[id], statuses)
	}
}

// hasDesktopSources reports whether the repository has the desktop renderer
// the badge source belongs to.
func (c *checker) hasDesktopSources() bool {
	info, err := os.Stat(filepath.Join(c.root, filepath.Dir(verificationPath)))
	return err == nil && info.IsDir()
}

func (c *checker) loadVerification() (verificationFile, error) {
	data, err := os.ReadFile(filepath.Join(c.root, verificationPath))
	if err != nil {
		return verificationFile{}, err
	}
	var file verificationFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return verificationFile{}, fmt.Errorf("parse: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return verificationFile{}, errors.New("parse: data after the top-level object")
	}
	if file.Version != 1 {
		return verificationFile{}, fmt.Errorf("version must be 1, got %d", file.Version)
	}
	if len(file.Adapters) == 0 {
		return verificationFile{}, errors.New("adapters must list every adapter of the engine table")
	}
	return file, nil
}

func statusByCriterion(reg registry) map[string]string {
	statuses := map[string]string{}
	for _, item := range reg.Features {
		for _, ac := range item.Acceptance {
			statuses[ac.ID] = ac.Status
		}
	}
	return statuses
}

func (c *checker) checkVerificationEntry(location string, entry verificationEntry, statuses map[string]string) {
	if (entry.Criterion == "") == (entry.VerifiedBy == "") {
		c.out.errorf(location, "name exactly one of criterion or verified_by")
		return
	}
	if entry.Met == nil {
		c.out.errorf(location, "met is required")
		return
	}
	proof, known := c.proofOf(entry, statuses)
	if !known {
		c.out.errorf(location, "%s is not in %s; name the adapter's real-CLI smoke criterion or feature", proof.id, featuresPath)
		return
	}
	if *entry.Met != proof.met {
		c.out.errorf(location, "met is %v but %s is %s in %s; set met to %v", *entry.Met, proof.id, proof.status, featuresPath, proof.met)
	}
}

// proofState is a verification entry's proof as the registry records it.
type proofState struct {
	id, status string
	met        bool
}

// proofOf looks up the entry's criterion, or its verified_by feature, and
// reports whether the registry has it.
func (c *checker) proofOf(entry verificationEntry, statuses map[string]string) (proofState, bool) {
	if entry.Criterion != "" {
		status, known := statuses[entry.Criterion]
		return proofState{entry.Criterion, status, status == criterionMet}, known
	}
	item := c.features[entry.VerifiedBy]
	if item == nil {
		return proofState{id: entry.VerifiedBy}, false
	}
	return proofState{entry.VerifiedBy, item.Status, item.Status == statusDone}, true
}
