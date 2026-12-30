package cliproc

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

const fakeSecret = "fake-secret-value"

func secretEnv(variables ...string) secrets.Env {
	var bindings []secrets.Binding
	for _, v := range variables {
		bindings = append(bindings, secrets.Binding{Variable: v, Secret: "login", Value: secrets.NewValue(fakeSecret)})
	}
	return secrets.NewEnv(bindings)
}

func plainFail(code, message string, _ error) error { return errors.New(code + ": " + message) }

func TestEnvironmentHoldsRefsThenSecrets(t *testing.T) {
	t.Setenv("TARMIND_REF", "from the runner")
	got, err := Environment{Refs: []string{"TARMIND_REF", "TARMIND_REF"}, Secrets: secretEnv("LOGIN_KEY")}.Build(plainFail)
	if err != nil || !reflect.DeepEqual(got, []string{"TARMIND_REF=from the runner", "LOGIN_KEY=" + fakeSecret}) {
		t.Fatalf("env = %q, %v", got, err)
	}
	if value, ok := Value(got, "LOGIN_KEY"); !ok || value != fakeSecret {
		t.Fatal("Value does not find the delivered secret")
	}
	if _, ok := Value(got, "LOGIN"); ok {
		t.Fatal("Value matches a prefix of a name")
	}
}

func TestEnvironmentRefusesWithoutShowingValues(t *testing.T) {
	t.Setenv("TARMIND_REF", fakeSecret)
	for name, e := range map[string]Environment{
		"reserved ref":    {Refs: []string{"HOME"}, Reserved: map[string]bool{"HOME": true}},
		"owned ref":       {Refs: []string{"TARMIND_REF"}, ReservedPrefixes: []string{"TARMIND_"}},
		"owned secret":    {Secrets: secretEnv("OWN_KEY"), ReservedPrefixes: []string{"OWN_"}},
		"missing ref":     {Refs: []string{"TARMIND_ABSENT"}},
		"reserved secret": {Secrets: secretEnv("HOME"), Reserved: map[string]bool{"HOME": true}},
		"secret over ref": {Refs: []string{"TARMIND_REF"}, Secrets: secretEnv("TARMIND_REF")},
		"odd secret name": {Secrets: secretEnv("ODD NAME")},
	} {
		env, err := e.Build(plainFail)
		if err == nil || env != nil || !strings.HasPrefix(err.Error(), "environment: ") || strings.Contains(err.Error(), fakeSecret) {
			t.Errorf("%s: env=%d err=%v", name, len(env), err)
		}
	}
}
