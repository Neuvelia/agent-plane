package agentctl

import "testing"

func TestScannerJudgesTheQuoteContext(t *testing.T) {
	cases := []struct {
		script string
		want   quoting
	}{
		{`echo {{ x }}`, unquoted},
		{`a={{ x }}; echo "$a"`, unquoted},
		{`echo "a {{ x }} b"`, doubleQuoted},
		{`( echo {{ x }} )`, unquoted},
		{`( echo "{{ x }}" )`, doubleQuoted},
		{`{ echo {{ x }}; }`, unquoted},
		{`echo "$(date)" {{ x }}`, unquoted},
		{`echo "${a:-b}" "{{ x }}"`, doubleQuoted},
		{`x=$(date '+%s)'); echo {{ x }}`, unquoted},
		{`echo 'it''s' {{ x }}`, unquoted},
		{`echo \' {{ x }}`, unquoted},
		{`echo "\"" {{ x }}`, unquoted},
		{`echo $'\'' {{ x }}`, unquoted},
		{`echo a#b {{ x }}`, unquoted},
		{`echo $# ${#a} {{ x }}`, unquoted},
		{`echo $(true)#b "{{ x }}"`, doubleQuoted},
		{"# it's a comment\necho {{ x }}", unquoted},
		{`(( 1 > 0 )) && echo {{ x }}`, unquoted},
		{`case $a in b) echo {{ x }};; esac`, unquoted},
		{"echo a\\\n# \"\necho {{ x }}", doubleQuoted}, // the joined line is a# and opens a quote

		{`echo '{{ x }}'`, untracked},
		{`echo 'a {{ x }} b'`, untracked},
		{`# {{ x }}`, untracked},
		{`true # {{ x }}`, untracked},
		{"echo `cat {{ x }}`", untracked},
		{`echo $(cat {{ x }})`, untracked},
		{`echo "$(cat {{ x }})"`, untracked},
		{`echo "$(cat "{{ x }}")"`, untracked},
		{`echo ${a:-{{ x }}}`, untracked},
		{`echo "${a:-{{ x }}}"`, untracked},
		{`echo $'{{ x }}'`, untracked},
		{`echo $"{{ x }}"`, untracked},
		{"cat <<EOF\n{{ x }}\nEOF", untracked},
		{"cat <<EOF\nit's\nEOF\necho {{ x }}", untracked},
		{`cat <<< {{ x }}`, untracked},
		{`echo $(( {{ x }} + 1 ))`, untracked},
		{`(( {{ x }} > 0 ))`, untracked},
		{`diff <(echo {{ x }}) b`, untracked},
		{`a=({{ x }})`, untracked},
		{`echo \{{ x }}`, untracked},
		{`echo "\{{ x }}"`, untracked},
		{`echo ${{ x }}`, untracked},
		{`echo "${{ x }}"`, untracked},
		{`echo "${a:-'}" {{ x }}`, untracked},
		{`echo $(case a in a) echo;; esac) {{ x }}`, untracked},
		{`echo $[1] {{ x }}`, untracked},
		{`echo "${a:-$'b'}" {{ x }}`, untracked},
		{`echo $( (true; echo {{ x }}) )`, untracked},
	}
	for _, c := range cases {
		found := scanPlaceholders(c.script)
		if len(found) != 1 {
			t.Fatalf("%q: %d placeholders", c.script, len(found))
		}
		if found[0].quoting != c.want || found[0].body != "x" {
			t.Errorf("%q: quoting %d body %q (%s), want %d", c.script, found[0].quoting, found[0].body, found[0].why, c.want)
		}
		if c.want == untracked && found[0].why == "" {
			t.Errorf("%q: no reason", c.script)
		}
	}
}

func FuzzScanPlaceholders(f *testing.F) {
	for _, seed := range []string{``, `{{`, `}}{{`, `"$({{ x }}`, "`\\", `$'`, `${"'`, "((<<{{a}}", "#\n{{\n}}", `\`, `$`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, script string) {
		last := 0
		for _, p := range scanPlaceholders(script) {
			if p.start < last || p.end < p.start+2 || p.end > len(script) {
				t.Fatalf("placeholder [%d,%d) after %d in %q", p.start, p.end, last, script)
			}
			last = p.end
		}
	})
}
