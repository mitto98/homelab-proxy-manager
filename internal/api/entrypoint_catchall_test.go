package api

import (
	"encoding/json"
	"fmt"
	"testing"
)

type catchAllFields struct {
	mode, scheme, host string
	port               int
	skip               bool
}

func catchAllOf(e Entrypoint) catchAllFields {
	return catchAllFields{string(e.CatchAll), string(e.CatchAllScheme), e.CatchAllHost, e.CatchAllPort, e.CatchAllSkipTlsVerify}
}

var noCatchAll = catchAllFields{mode: "none", scheme: "http"}

const forwardBody = `{"name":"external","httpsPort":8443,"catchAll":"forward","catchAllScheme":"https",` +
	`"catchAllHost":"  NAS.Lan ","catchAllPort":9000,"catchAllSkipTlsVerify":true}`

func TestEntrypointCatchAllCRUD(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)

	res := do(t, c, "POST", ts.URL+"/api/entrypoints", forwardBody)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	created := decodeEntrypoint(t, res)
	want := catchAllFields{"forward", "https", "nas.lan", 9000, true}
	url := fmt.Sprintf("%s/api/entrypoints/%d", ts.URL, created.Id)

	check := func(step string, e Entrypoint, want catchAllFields) {
		t.Helper()
		if got := catchAllOf(e); got != want {
			t.Errorf("%s: %+v, want %+v", step, got, want)
		}
		if got := catchAllOf(decodeEntrypoint(t, do(t, c, "GET", url, ""))); got != want {
			t.Errorf("%s, get: %+v, want %+v", step, got, want)
		}
		var list []Entrypoint
		if err := json.NewDecoder(do(t, c, "GET", ts.URL+"/api/entrypoints", "").Body).Decode(&list); err != nil ||
			len(list) != 2 || catchAllOf(list[0]) != noCatchAll || catchAllOf(list[1]) != want {
			t.Errorf("%s, list: %+v, %v", step, list, err)
		}
	}
	check("create", created, want)

	put := func(step, body string, want catchAllFields) {
		t.Helper()
		res := do(t, c, "PUT", url, body)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d", step, res.StatusCode)
		}
		check(step, decodeEntrypoint(t, res), want)
	}
	// Scheme and skip default to http and false.
	put("forward defaults", `{"name":"external","httpsPort":8443,"catchAll":"forward","catchAllHost":"fd00::1","catchAllPort":80}`,
		catchAllFields{"forward", "http", "fd00::1", 80, false})
	// Upstream fields are cleared unless the mode is forward, even invalid ones.
	put("page", `{"name":"external","httpsPort":8443,"catchAll":"page","catchAllScheme":"https","catchAllHost":"not a host","catchAllPort":70000,"catchAllSkipTlsVerify":true}`,
		catchAllFields{mode: "page", scheme: "http"})
	put("forward again", forwardBody, want)
	// PUT replaces: an absent catchAll means none.
	put("reset", `{"name":"external","httpsPort":8443}`, noCatchAll)
	put("forward once more", forwardBody, want)
	put("absent mode with upstream", `{"name":"external","httpsPort":8443,"catchAllHost":"nas","catchAllPort":80}`, noCatchAll)
}

func TestEntrypointCatchAllDefaultsOnCreate(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	res := do(t, c, "POST", ts.URL+"/api/entrypoints", goodEntrypoint)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	if got := catchAllOf(decodeEntrypoint(t, res)); got != noCatchAll {
		t.Errorf("create without catchAll: %+v, want %+v", got, noCatchAll)
	}
}

func TestEntrypointCatchAllValidationErrors(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	const base = `{"name":"n","httpsPort":8443,`
	for name, tc := range map[string]struct{ rest, field string }{
		"unknown mode":   {`"catchAll":"redirect"}`, "catchAll"},
		"unknown scheme": {`"catchAll":"forward","catchAllScheme":"ftp","catchAllHost":"nas","catchAllPort":80}`, "catchAllScheme"},
		"host missing":   {`"catchAll":"forward","catchAllPort":80}`, "catchAllHost"},
		"url as host":    {`"catchAll":"forward","catchAllHost":"http://nas","catchAllPort":80}`, "catchAllHost"},
		"port missing":   {`"catchAll":"forward","catchAllHost":"nas"}`, "catchAllPort"},
		"port too high":  {`"catchAll":"forward","catchAllHost":"nas","catchAllPort":65536}`, "catchAllPort"},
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
