package api

import (
	"encoding/json"
	"fmt"
	"testing"
)

type passthroughFields struct {
	catchAllFields
	proxy bool
}

func passthroughOf(e Entrypoint) passthroughFields {
	return passthroughFields{catchAllOf(e), e.CatchAllProxyProtocol}
}

const passthroughBody = `{"name":"external","httpsPort":8443,"catchAll":"passthrough",` +
	`"catchAllHost":"  NAS.Lan ","catchAllPort":443,"catchAllProxyProtocol":true}`

func TestEntrypointPassthroughCRUD(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)

	res := do(t, c, "POST", ts.URL+"/api/entrypoints", passthroughBody)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	created := decodeEntrypoint(t, res)
	want := passthroughFields{catchAllFields{"passthrough", "http", "nas.lan", 443, false}, true}
	url := fmt.Sprintf("%s/api/entrypoints/%d", ts.URL, created.Id)

	check := func(step string, e Entrypoint, want passthroughFields) {
		t.Helper()
		if got := passthroughOf(e); got != want {
			t.Errorf("%s: %+v, want %+v", step, got, want)
		}
		if got := passthroughOf(decodeEntrypoint(t, do(t, c, "GET", url, ""))); got != want {
			t.Errorf("%s, get: %+v, want %+v", step, got, want)
		}
		var list []Entrypoint
		if err := json.NewDecoder(do(t, c, "GET", ts.URL+"/api/entrypoints", "").Body).Decode(&list); err != nil ||
			len(list) != 2 || passthroughOf(list[1]) != want {
			t.Errorf("%s, list: %+v, %v", step, list, err)
		}
	}
	check("create", created, want)

	put := func(step, body string, want passthroughFields) {
		t.Helper()
		res := do(t, c, "PUT", url, body)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d", step, res.StatusCode)
		}
		check(step, decodeEntrypoint(t, res), want)
	}
	// Scheme and skip verify mean nothing here, so they are reset.
	put("scheme and skip", `{"name":"external","httpsPort":8443,"catchAll":"passthrough","catchAllScheme":"https",`+
		`"catchAllHost":"nas.lan","catchAllPort":443,"catchAllSkipTlsVerify":true,"catchAllProxyProtocol":true}`, want)
	// PUT replaces: an absent catchAllProxyProtocol means false.
	off := want
	off.proxy = false
	put("without PROXY protocol", `{"name":"external","httpsPort":8443,"catchAll":"passthrough","catchAllHost":"nas.lan","catchAllPort":443}`, off)
	put("passthrough again", passthroughBody, want)
	put("forward", `{"name":"external","httpsPort":8443,"catchAll":"forward","catchAllHost":"nas.lan","catchAllPort":443,"catchAllProxyProtocol":true}`,
		passthroughFields{catchAllFields: catchAllFields{"forward", "http", "nas.lan", 443, false}})
}

func TestEntrypointPassthroughValidationErrors(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	const base = `{"name":"n","httpsPort":8443,"catchAll":"passthrough",`
	for name, tc := range map[string]struct{ rest, field string }{
		"host missing":  {`"catchAllPort":443}`, "catchAllHost"},
		"url as host":   {`"catchAllHost":"https://nas","catchAllPort":443}`, "catchAllHost"},
		"port missing":  {`"catchAllHost":"nas"}`, "catchAllPort"},
		"port too high": {`"catchAllHost":"nas","catchAllPort":65536}`, "catchAllPort"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, m := range []struct{ method, url string }{
				{"POST", ts.URL + "/api/entrypoints"},
				{"PUT", ts.URL + "/api/entrypoints/999"},
			} {
				res := do(t, c, m.method, m.url, base+tc.rest)
				if res.StatusCode != 400 {
					t.Fatalf("%s: status %d, want 400", m.method, res.StatusCode)
				}
				if e := decodeError(t, res); e.Field == nil || *e.Field != tc.field {
					t.Errorf("%s: error %+v, want field %q", m.method, e, tc.field)
				}
			}
		})
	}
}
