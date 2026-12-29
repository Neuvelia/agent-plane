package model

import (
	"bytes"
	"errors"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// keyTargetName names the endpoint key in a scan finding.
const keyTargetName = "endpoint_key"

// needle is one secret and every form of it the scan looks for.
type needle struct {
	name  string
	forms [][]byte
}

// scanner looks for resolved secrets in outgoing content (F1.6b FR 16). It
// finds the forms of secrets.Forms and nothing else: a value shorter than
// secrets.MinFormLength is found only as it is, as ADR-0029 redacts it.
type scanner struct{ needles []needle }

// newScanner fails closed on a value it cannot scan for, and on more or larger
// secrets than the redaction set allows.
func newScanner(targets []secrets.ScanTarget, key secrets.Value) (scanner, error) {
	if len(targets) > secrets.MaxSecrets {
		return scanner{}, errors.New("secret scan: too many secrets")
	}
	if key.Reveal() != "" {
		target, err := secrets.NewScanTarget(keyTargetName, key)
		if err != nil {
			return scanner{}, err
		}
		targets = append([]secrets.ScanTarget{target}, targets...)
	}
	var s scanner
	for _, target := range targets {
		value := target.Value().Reveal()
		if value == "" || len(value) > secrets.MaxSecretBytes {
			return scanner{}, errors.New("secret scan: a secret value cannot be scanned")
		}
		s.needles = append(s.needles, needle{name: target.Name(), forms: secrets.Forms(value)})
	}
	return s, nil
}

// find returns the secret with the earliest match in text, and its offset.
func (s scanner) find(text []byte) (string, int, bool) {
	name, offset := "", -1
	for _, n := range s.needles {
		for _, form := range n.forms {
			if at := bytes.Index(text, form); at >= 0 && (offset < 0 || at < offset) {
				name, offset = n.name, at
			}
		}
	}
	return name, offset, offset >= 0
}

// scanned is what one request would send: the body bytes, the decoded strings a
// provider reads from them, and the content before framing and JSON encoding.
type scanned struct {
	host    string
	urlPath string
	model   string
	prompt  prompt
	body    []byte
}

// check scans paths first, so that a later finding may name a path safely. The
// plain parts come before the framed messages and the raw body: they give the
// precise place, and JSON escaping cannot hide a value from them.
func (s scanner) check(out scanned) error {
	var parts []part
	for _, p := range out.prompt.parts {
		if p.path != "" {
			parts = append(parts, part{name: "a file path", lineless: true, texts: []string{p.path}})
		}
	}
	parts = append(parts, out.prompt.parts...)
	parts = append(parts,
		part{name: "the model name", lineless: true, texts: []string{out.model}},
		part{name: "the endpoint host", lineless: true, texts: []string{out.host}},
		part{name: "the endpoint URL path", lineless: true, texts: []string{out.urlPath}},
		part{name: "the request", lineless: true, texts: []string{out.prompt.system, out.prompt.user, string(out.body)}})
	return s.scan(parts)
}

// scan reports the first secret found, in the order of the parts.
func (s scanner) scan(parts []part) error {
	for _, p := range parts {
		for _, text := range p.texts {
			if name, offset, found := s.find([]byte(text)); found {
				return p.finding(name, text[:offset])
			}
		}
	}
	return nil
}

// finding reports the secret name found after before in one text of the part.
func (p part) finding(name, before string) *EgressError {
	line := 0
	if !p.lineless {
		line = 1 + strings.Count(before, "\n")
	}
	return &EgressError{Code: CodeEgressSecret, Secret: name, Part: p.name, Path: p.path, Line: line}
}
