package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func getLog(t *testing.T, c *http.Client, url string) LogLines {
	t.Helper()
	res := do(t, c, "GET", url, "")
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("GET %s: %d %s", url, res.StatusCode, b)
	}
	var l LogLines
	if err := json.Unmarshal(b, &l); err != nil {
		t.Fatal(err)
	}
	return l
}

// The Logs page asks for the tail first (no "after"), then polls with the
// returned offset for new lines.
func TestReadTraefikAndAccessLogs(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)

	// The Panel's start-up creates <data>/logs; the test server skips it.
	logs := filepath.Join(data, "logs")
	if err := os.MkdirAll(logs, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "traefik.log"), []byte("t1\nt2\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "access.log"), []byte("a1\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	tr := getLog(t, c, ts.URL+"/api/logs/traefik")
	if want := []string{"t1", "t2"}; !reflect.DeepEqual(tr.Lines, want) || tr.Next != 6 {
		t.Fatalf("traefik tail = %+v, want %q next 6", tr, want)
	}
	acc := getLog(t, c, ts.URL+"/api/logs/access")
	if want := []string{"a1"}; !reflect.DeepEqual(acc.Lines, want) || acc.Next != 3 {
		t.Fatalf("access tail = %+v, want %q next 3", acc, want)
	}

	f, err := os.OpenFile(filepath.Join(logs, "access.log"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("a2\n")
	f.Close()
	acc = getLog(t, c, ts.URL+"/api/logs/access?after=3")
	if want := []string{"a2"}; !reflect.DeepEqual(acc.Lines, want) || acc.Next != 6 {
		t.Fatalf("access follow = %+v, want %q next 6", acc, want)
	}
}

func TestReadUnknownLogIsNotFound(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	if res := do(t, c, "GET", ts.URL+"/api/logs/..%2Fpanel.db", ""); res.StatusCode != 404 && res.StatusCode != 400 {
		t.Fatalf("unknown log: %d, want 404 or 400", res.StatusCode)
	}
}
