package secrets

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Redaction-set bounds (F3.8 decision 8). They keep the per-byte scan cost
// predictable; exceeding them is a preflight error, never a silent skip.
const (
	MaxSecrets     = 64
	MaxSecretBytes = 16 * 1024
	// MaxForms is per value. A value has at most 21 whole-value forms (42 with
	// surrounding white space) and up to three per line; 512 holds PEM text (64 characters a line) of any size up to
	// MaxSecretBytes, such as a certificate chain.
	MaxForms = 512

	// MinFormLength is the shortest value that gets encoded forms; shorter
	// values would corrupt ordinary output, so they are redacted raw only.
	MinFormLength = 8
)

// Forms returns the byte strings a redactor must replace for one secret value:
// the raw bytes and, from MinFormLength bytes up, lower and upper hex, the query
// and path percent-encodings with upper or lower hex digits, standard and URL-safe
// Base64 for each of the three alignments the secret can take inside a larger
// blob, and the JSON string escaping with and without HTML escaping. A value of
// several lines also has its LF and CRLF spellings (raw and JSON) and each line,
// without surrounding white space, of at least MinFormLength bytes that is not
// an armor line such as "-----BEGIN ...-----". A value with surrounding white
// space also has all of these forms of the value without it, when that is at
// least MinFormLength bytes. Hashes, truncation, MIME
// wrapping and other encodings are not covered. The forms are unique; ordering
// is the caller's concern. Forms does not apply MaxForms: the caller refuses a
// value that has more.
func Forms(value string) [][]byte {
	if value == "" {
		return nil
	}
	forms := newFormSet()
	forms.add(value)
	if len(value) < MinFormLength {
		return forms.list
	}
	forms.addEncoded(value)
	// A value is often stored with a newline or a space that its reader drops.
	if trimmed := strings.TrimSpace(value); trimmed != value && len(trimmed) >= MinFormLength {
		forms.add(trimmed)
		forms.addEncoded(trimmed)
	}
	return forms.list
}

// addEncoded adds the encoded forms and line shapes of value, not its raw bytes.
func (f *formSet) addEncoded(value string) {
	raw := []byte(value)
	lower := hex.EncodeToString(raw)
	f.add(lower)
	f.add(strings.ToUpper(lower))
	// Vary only the escape digits. Literal letters retain their original case.
	for _, digits := range []string{"0123456789ABCDEF", "0123456789abcdef"} {
		f.add(percentEncode(value, queryComponent, digits))
		f.add(percentEncode(value, pathComponent, digits))
	}
	for k := 0; k < 3; k++ {
		f.add(stableBase64(base64.RawStdEncoding, raw, k))
		f.add(stableBase64(base64.RawURLEncoding, raw, k))
	}
	f.addEscaped(value)
	if strings.Contains(value, "\n") {
		f.addLineShapes(value)
	}
}

// addEscaped adds value as the content of a JSON string. Text that is not UTF-8
// has no faithful JSON spelling and gets none.
func (f *formSet) addEscaped(value string) {
	if !utf8.ValidString(value) {
		return
	}
	for _, escapeHTML := range []bool{true, false} {
		var out strings.Builder
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(escapeHTML)
		if encoder.Encode(value) == nil { // a string always encodes
			f.add(strings.TrimSuffix(strings.TrimPrefix(out.String(), `"`), "\"\n"))
		}
	}
}

// addLineShapes adds the spellings of a multi-line value: both line endings and
// each distinctive line on its own.
func (f *formSet) addLineShapes(value string) {
	lf := strings.ReplaceAll(value, "\r\n", "\n")
	for _, spelled := range []string{lf, strings.ReplaceAll(lf, "\n", "\r\n")} {
		f.add(spelled)
		f.addEscaped(spelled)
	}
	for _, line := range strings.Split(lf, "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= MinFormLength && !armorLine(line) {
			f.add(line)
			f.addEscaped(line)
		}
	}
}

// armorLine reports a header or footer that every key or certificate of its
// kind shares, so masking it would damage unrelated output.
func armorLine(line string) bool {
	return strings.HasPrefix(line, "----") && strings.HasSuffix(line, "----")
}

type urlComponent int

const (
	queryComponent urlComponent = iota
	pathComponent
)

// percentEncode matches net/url's QueryEscape (space becomes '+')
// and PathEscape ("$&+=:@" stay literal). It is written out here
// because a domain package that net/url would pull into the dependency graph
// breaks the capability package's no-network-dependency guarantee.
func percentEncode(s string, component urlComponent, digits string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case unreserved(c):
			b.WriteByte(c)
		case component == queryComponent && c == ' ':
			b.WriteByte('+')
		case component == pathComponent && strings.IndexByte("$&+=:@", c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		}
	}
	return b.String()
}

func unreserved(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0
}

// stableBase64 returns the characters of the unpadded encoding that depend only
// on the secret's bytes when k unknown bytes precede it: character i covers
// bits [6i, 6i+6) and the secret occupies bits [8k, 8(k+n)).
func stableBase64(enc *base64.Encoding, secret []byte, k int) string {
	padded := make([]byte, k, k+len(secret))
	padded = append(padded, secret...)
	encoded := enc.EncodeToString(padded)
	start, end := (8*k+5)/6, 8*(k+len(secret))/6
	if start >= end {
		return ""
	}
	return encoded[start:end]
}

type formSet struct {
	seen map[string]bool
	list [][]byte
}

func newFormSet() *formSet { return &formSet{seen: map[string]bool{}} }

func (f *formSet) add(s string) {
	if s == "" || f.seen[s] {
		return
	}
	f.seen[s] = true
	f.list = append(f.list, []byte(s))
}
