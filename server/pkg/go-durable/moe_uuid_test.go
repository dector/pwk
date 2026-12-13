package durable

import (
	"errors"
	"testing"

	"github.com/MoeForge/moejs"
)

func TestMoeBootRandomUUID(t *testing.T) {
	script, err := moejs.CompileScript("uuid.js", moeBoot+`crypto.randomUUID();`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, entropy, want string }{
		{"clear bits", "0123456789abfcdeff23456789abcdef", "01234567-89ab-4cde-bf23-456789abcdef"},
		{"set bits", "fedcba987654032101dcba9876543210", "fedcba98-7654-4321-81dc-ba9876543210"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := moejs.NewRuntime(moejs.Options{})
			calls := 0
			if err := rt.SetGlobal("hostRandomHex", moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
				calls++
				if len(args) == 1 {
					if n, ok := args[0].IsInt32(); ok && n == 16 {
						return moejs.String(tc.entropy), nil
					}
				}
				return moejs.Undefined(), errors.New("expected a request for 16 random bytes")
			})); err != nil {
				t.Fatal(err)
			}
			got, err := rt.RunScript(script)
			if err != nil {
				t.Fatal(err)
			}
			if !got.IsString() || got.String() != tc.want || calls != 1 {
				t.Fatalf("randomUUID() = %q with %d entropy calls; want %q with one call", got.String(), calls, tc.want)
			}
		})
	}
}
