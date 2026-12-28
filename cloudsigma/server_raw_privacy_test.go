package cloudsigma

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Keep synthetic payloads out of failure output: formatting diagnostics can
// otherwise disclose the exact marker this test is meant to protect.
func TestServerRawNestedFormattingDoesNotExposePayload(t *testing.T) {
	const body = `{"uuid":"server_8","meta":{"private":"SYNTHETIC-SECRET-MARKER"}}`
	p := newServerRawProbe(t, body)
	got, _, err := p.client.Servers.GetRaw(context.Background(), "server_8")
	if err != nil || got == nil || p.calls != 1 || p.body.closes != 1 {
		t.Fatal("synthetic raw read failed")
	}
	type privateContainer struct{ nested ServerRaw }
	copyValue := *got
	items := []any{privateContainer{nested: copyValue}, struct{ nested struct{ raw ServerRaw } }{nested: struct{ raw ServerRaw }{raw: copyValue}}}
	for _, item := range items {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%p", "%b", "%d", "%c"} {
			formatted := fmt.Sprintf(verb, item)
			if strings.Contains(formatted, "SYNTHETIC-SECRET-MARKER") || strings.Contains(formatted, "private-server") {
				t.Errorf("nested formatting exposed payload for verb %q", verb)
			}
		}
	}

	first, second := got.Bytes(), got.Bytes()
	if string(first) != body || string(second) != body {
		t.Fatal("Bytes did not preserve exact synthetic response")
	}
	first[0] = 'X'
	if string(got.Bytes()) != body {
		t.Fatal("Bytes result aliases stored payload")
	}
}
