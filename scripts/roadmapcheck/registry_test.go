package main

import (
	"strings"
	"testing"
)

func TestSingleRegistryDocument(t *testing.T) {
	for _, path := range []string{featuresPath, phasesPath} {
		for _, tc := range []struct{ name, tail, want string }{
			{"comment after explicit end", "...\n# end\n", ""},
			{"empty second document", "---\n", "expected exactly one YAML document"},
			{"second document", "---\nschema_version: 1\n", "expected exactly one YAML document"},
			{"invalid trailing document", "---\nbroken: [\n", "yaml:"},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				features, phases := validFeatures, validPhases
				if path == featuresPath {
					features += tc.tail
				} else {
					phases += tc.tail
				}
				root := fixture(t, features, phases, taggedTest)
				_, _, err := loadRegistry(root)
				if tc.want == "" {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "parse "+path+": "+tc.want) {
					t.Fatalf("want %s error for %s, got %v", tc.want, path, err)
				}
			})
		}
	}
}
