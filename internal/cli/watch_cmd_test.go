package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

const watchTrackURI = "x-sonos-spotify:spotify:track:abc?sid=9&flags=0&sn=4"

func TestWatchCmdValidatesTarget(t *testing.T) {
	flags := &rootFlags{Timeout: 100 * time.Millisecond, Format: formatPlain}
	cmd := newWatchCmd(flags)
	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--duration", "10ms"})
	if err := cmd.ExecuteContext(context.Background()); err == nil {
		t.Fatalf("expected error")
	}
}

func TestWatchCmdTrackOutput(t *testing.T) {
	payload, err := os.ReadFile("../sonos/testdata/last_change_track.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{formatJSON, formatPlain, formatTSV} {
		t.Run(format, func(t *testing.T) {
			got := runWatchNotify(t, format, string(payload), "transport_state")
			switch format {
			case formatJSON:
				var ev watchEvent
				if err := json.Unmarshal([]byte(got), &ev); err != nil {
					t.Fatal(err)
				}
				want := sonos.DIDLItem{ID: "-1", Title: "I'm Testing", Artist: "Example Artist", Album: "Example Album", URI: "x-sonos-spotify:spotify:track:abc?sid=9&flags=0"}
				if ev.Time.IsZero() || ev.SID != "uuid:avt" || ev.Seq != "1" || ev.Service != "avtransport" ||
					ev.Vars["current_track_uri"] != watchTrackURI || ev.Vars["current_track_duration"] != "0:05:09" ||
					!strings.HasPrefix(ev.Vars["current_track_meta_data"], "<DIDL-Lite ") || ev.Vars["parse_error"] != "" ||
					ev.Vars["sleep_timer_generation"] != "0" || ev.NowPlaying == nil || *ev.NowPlaying != want {
					t.Fatalf("unexpected JSON output: %s", got)
				}
			case formatPlain:
				if !strings.Contains(got, "[avtransport]") || !strings.Contains(got, "current_track_meta_data=I'm Testing / Example Artist / Example Album") ||
					!strings.Contains(got, "current_track_uri="+watchTrackURI) || strings.Contains(got, "<DIDL-Lite") {
					t.Fatalf("unexpected plain output: %s", got)
				}
			case formatTSV:
				vars := watchTSVVars(t, got)
				if vars["current_track_uri"] != watchTrackURI || vars["current_track_duration"] != "0:05:09" ||
					!strings.HasPrefix(vars["current_track_meta_data"], "<DIDL-Lite ") ||
					!strings.Contains(vars["current_track_meta_data"], "I&apos;m Testing") || vars["sleep_timer_generation"] != "0" {
					t.Fatalf("unexpected TSV output: %s", got)
				}
			}
		})
	}
}

func TestWatchCmdPartialEvent(t *testing.T) {
	payload := `<propertyset><property><LastChange>&lt;Event&gt;&lt;InstanceID&gt;&lt;TransportState val="PLAYING"/&gt;</LastChange></property></propertyset>`
	got := runWatchNotify(t, formatPlain, payload, "transport_state")
	if !strings.Contains(got, "[avtransport]") || !strings.Contains(got, "parse_error=") || !strings.Contains(got, "transport_state=PLAYING") {
		t.Fatalf("unexpected plain output: %s", got)
	}
}

func TestWatchCmdTSVFlattensValues(t *testing.T) {
	payload := `<propertyset><property><LastChange>&lt;Event&gt;&lt;InstanceID&gt;&lt;Track val="one&amp;#9;two&amp;#10;three&amp;#13;four"/&gt;&lt;/InstanceID&gt;&lt;/Event&gt;</LastChange></property></propertyset>`
	got := runWatchNotify(t, formatTSV, payload, "\ttrack\t")
	if vars := watchTSVVars(t, got); vars["track"] != "one two three four" {
		t.Fatalf("unexpected TSV output: %q", got)
	}
}

func watchTSVVars(t *testing.T, output string) map[string]string {
	t.Helper()
	vars := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimSuffix(output, "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 5 || fields[1] != "avtransport" || fields[2] != "uuid:avt" {
			t.Fatalf("unexpected TSV line: %q", line)
		}
		if _, err := time.Parse(time.RFC3339Nano, fields[0]); err != nil {
			t.Fatal(err)
		}
		vars[fields[3]] = fields[4]
	}
	return vars
}

type watchOutput struct {
	buf    bytes.Buffer
	match  string
	cancel context.CancelFunc
}

func (w *watchOutput) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if bytes.Contains(p, []byte(w.match)) {
		w.cancel()
	}
	return n, err
}

func runWatchNotify(t *testing.T, format, payload, match string) string {
	t.Helper()

	oldNew := newSonosClient
	t.Cleanup(func() { newSonosClient = oldNew })
	newSonosClient = func(ip string, timeout time.Duration) *sonos.Client {
		return &sonos.Client{IP: ip, HTTP: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			switch r.Method {
			case http.MethodPost:
				return watchResponse(http.StatusBadRequest, "", ""), nil
			case "SUBSCRIBE":
				if strings.Contains(r.URL.Path, "/AVTransport/") {
					// Deliver the initial NOTIFY before the command can register the SID.
					callback := strings.Trim(r.Header.Get("CALLBACK"), "<>")
					req, err := http.NewRequestWithContext(r.Context(), "NOTIFY", callback, strings.NewReader(payload))
					if err != nil {
						return nil, err
					}
					req.Header.Set("SID", "uuid:avt")
					req.Header.Set("SEQ", "1")
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						return nil, err
					}
					_ = resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
						return nil, fmt.Errorf("notify returned %s", resp.Status)
					}
					return watchResponse(http.StatusOK, "uuid:avt", "Second-1800"), nil
				}
				return watchResponse(http.StatusOK, "uuid:rc", "Second-1800"), nil
			case "UNSUBSCRIBE":
				return watchResponse(http.StatusOK, "", ""), nil
			default:
				return nil, fmt.Errorf("unexpected request: %s %s", r.Method, r.URL)
			}
		})}}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out := &watchOutput{match: match, cancel: cancel}
	cmd := newWatchCmd(&rootFlags{IP: "127.0.0.1", Timeout: time.Second, Format: format})
	cmd.SetArgs([]string{})
	cmd.SetOut(out)
	cmd.SetErr(newDiscardWriter())
	if err := cmd.ExecuteContext(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.buf.String(), match) {
		t.Fatalf("watch exited before emitting an event: %q", out.buf.String())
	}
	return out.buf.String()
}

func watchResponse(code int, sid, timeout string) *http.Response {
	resp := &http.Response{
		Status:     fmt.Sprintf("%d %s", code, http.StatusText(code)),
		StatusCode: code,
		Header:     make(http.Header),
		Body:       http.NoBody,
	}
	resp.Header.Set("SID", sid)
	resp.Header.Set("TIMEOUT", timeout)
	return resp
}
