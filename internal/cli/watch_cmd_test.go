package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

const watchTrackURI = "x-sonos-spotify:spotify:track:abc?sid=9&flags=0&sn=4"

func TestWatchCmdTrackOutput(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	payload := `<propertyset><property><LastChange>&lt;Event&gt;&lt;InstanceID&gt;&lt;TransportState val="PLAYING"/&gt;</LastChange></property></propertyset>`
	got := runWatchNotify(t, formatPlain, payload, "transport_state")
	if !strings.Contains(got, "[avtransport]") || !strings.Contains(got, "parse_error=") || !strings.Contains(got, "transport_state=PLAYING") {
		t.Fatalf("unexpected plain output: %s", got)
	}
}

func TestWatchCmdTSVFlattensValues(t *testing.T) {
	t.Parallel()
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

	h := newHousehold(t)
	h.localIP = func(context.Context, string) (string, error) { return "127.0.0.1", nil }
	h.override["SUBSCRIBE /MediaRenderer/AVTransport/Event"] = func(r *http.Request, _ string) (*http.Response, error) {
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
	h.override["SUBSCRIBE /MediaRenderer/RenderingControl/Event"] = func(*http.Request, string) (*http.Response, error) {
		return watchResponse(http.StatusOK, "uuid:rc", "Second-1800"), nil
	}
	for _, service := range []string{"AVTransport", "RenderingControl"} {
		h.override["UNSUBSCRIBE /MediaRenderer/"+service+"/Event"] = func(*http.Request, string) (*http.Response, error) { return watchResponse(http.StatusOK, "", ""), nil }
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	out := &watchOutput{match: match, cancel: cancel}
	cmd, err := h.root()
	if err != nil {
		t.Fatal(err)
	}
	cmd.SetArgs([]string{"watch", "--ip", h.den.ip, "--format", format})
	cmd.SetOut(out)
	cmd.SetErr(&h.stderr)
	if code := execute(ctx, cmd); code != 0 || h.stderr.Len() != 0 {
		t.Fatalf("watch exit %d: %s", code, h.stderr.String())
	}
	if !strings.Contains(out.buf.String(), match) {
		t.Fatalf("watch exited before emitting an event: %q", out.buf.String())
	}
	if len(h.requests) != 5 || h.requests[1] != "Office SUBSCRIBE /MediaRenderer/AVTransport/Event" {
		t.Fatal(h.requests)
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

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestWatchNotifyRejectsOversizedBodies(t *testing.T) {
	t.Parallel()
	subs := newWatchSubscriptions(&sonos.Client{}, "")
	for _, tc := range []struct {
		method string
		size   int
		status int
	}{
		{http.MethodGet, 0, http.StatusMethodNotAllowed},
		{"NOTIFY", 1 << 20, http.StatusOK},
		{"NOTIFY", 1<<20 + 1, http.StatusRequestEntityTooLarge},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, "/notify", strings.NewReader(strings.Repeat(" ", tc.size)))
		r.ContentLength = -1
		subs.notify(w, r)
		if w.Code != tc.status {
			t.Errorf("%s with %d bytes: got HTTP %d, want %d", tc.method, tc.size, w.Code, tc.status)
		}
	}
	if len(subs.events) != 1 {
		t.Errorf("events = %d, want only the event within the body limit", len(subs.events))
	}
}

func TestWatchRenewsAtHalfGrantedLease(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var renewals []time.Duration
		start := time.Now()
		subs := watchSubscriptionsForTest(func(r *http.Request) (*http.Response, error) {
			if r.Method == "UNSUBSCRIBE" {
				return watchResponse(http.StatusOK, "", ""), nil
			}
			if got := r.Header.Get("TIMEOUT"); got != "Second-1800" {
				t.Errorf("requested timeout = %q", got)
			}
			if strings.Contains(r.URL.Path, "/RenderingControl/") {
				if r.Header.Get("SID") != "" {
					t.Error("renewed an infinite lease")
				}
				return watchResponse(http.StatusOK, "uuid:rc", "Second-infinite"), nil
			}
			if r.Header.Get("SID") == "" {
				return watchResponse(http.StatusOK, "uuid:avt", "Second-10"), nil
			}
			renewals = append(renewals, time.Since(start))
			if len(renewals) == 1 {
				return watchResponse(http.StatusOK, "", "Second-4"), nil
			}
			return watchResponse(http.StatusOK, "", "Second-infinite"), nil
		})
		if err := subs.start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer subs.close()
		<-time.After(2 * time.Hour)
		synctest.Wait()
		if want := []time.Duration{5 * time.Second, 7 * time.Second}; !slices.Equal(renewals, want) {
			t.Fatalf("renewed at %v, want %v", renewals, want)
		}
	})
}

func TestWatchRecoversSubscription(t *testing.T) {
	t.Parallel()
	for _, networkError := range []bool{false, true} {
		t.Run(fmt.Sprintf("network_error=%v", networkError), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var attempts []time.Duration
				var cleaned []string
				var subs *watchSubscriptions
				subs = watchSubscriptionsForTest(func(r *http.Request) (*http.Response, error) {
					sid := r.Header.Get("SID")
					switch {
					case r.Method == "UNSUBSCRIBE":
						if strings.Contains(r.URL.Path, "/AVTransport/") {
							cleaned = append(cleaned, sid)
						}
						return watchResponse(http.StatusOK, "", ""), nil
					case strings.Contains(r.URL.Path, "/RenderingControl/"):
						return watchResponse(http.StatusOK, "uuid:rc", "Second-infinite"), nil
					case sid == "uuid:old":
						if networkError {
							return nil, errors.New("speaker offline")
						}
						return watchResponse(http.StatusPreconditionFailed, "", ""), nil
					case time.Now().Equal(start):
						return watchResponse(http.StatusOK, "uuid:old", "Second-2"), nil
					}

					attempts = append(attempts, time.Since(start))
					if len(attempts) < 8 {
						return nil, errors.New("speaker offline")
					}
					w := httptest.NewRecorder()
					notify := httptest.NewRequest("NOTIFY", "/notify", strings.NewReader("<propertyset/>"))
					notify.Header.Set("SID", "uuid:new")
					subs.notify(w, notify)
					return watchResponse(http.StatusOK, "uuid:new", "Second-infinite"), nil
				})
				if err := subs.start(t.Context()); err != nil {
					t.Fatal(err)
				}
				<-time.After(3 * time.Minute)
				synctest.Wait()
				subs.close()
				want := []time.Duration{
					time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
					16 * time.Second, 32 * time.Second, 62 * time.Second, 92 * time.Second,
				}
				if !slices.Equal(attempts, want) {
					t.Errorf("fresh subscription attempts at %v, want %v", attempts, want)
				}
				if len(subs.events) != 1 {
					t.Fatalf("events = %d, want one", len(subs.events))
				}
				if ev := <-subs.events; ev.Service != "avtransport" || ev.SID != "uuid:new" {
					t.Errorf("unexpected recovered event: %+v", ev)
				}
				if len(subs.messages) != 2 {
					t.Fatalf("status messages = %d, want two", len(subs.messages))
				}
				if got := <-subs.messages; !strings.Contains(got, "avtransport subscription interrupted") {
					t.Errorf("unexpected interruption: %q", got)
				}
				if got := <-subs.messages; got != "watch: avtransport subscription recovered" {
					t.Errorf("unexpected recovery: %q", got)
				}
				if !slices.Equal(cleaned, []string{"uuid:old", "uuid:new"}) {
					t.Errorf("cleanup SIDs = %v, want the replaced lease and then the live one", cleaned)
				}
				stale := httptest.NewRequest("NOTIFY", "/notify", strings.NewReader("<propertyset/>"))
				stale.Header.Set("SID", "uuid:old")
				subs.notify(httptest.NewRecorder(), stale)
				if len(subs.events) != 0 {
					t.Errorf("event from the replaced lease was delivered twice")
				}
			})
		})
	}
}

func TestWatchUnsubscribesConcurrentlyWithDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		type request struct {
			sid string
			at  time.Time
		}
		started := make(chan request, 2)
		subs := watchSubscriptionsForTest(func(r *http.Request) (*http.Response, error) {
			if r.Method == "UNSUBSCRIBE" {
				started <- request{r.Header.Get("SID"), time.Now()}
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return watchResponse(http.StatusOK, r.URL.Path, "Second-infinite"), nil
		})
		if err := subs.start(t.Context()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		subs.close()
		if elapsed := time.Since(start); elapsed != 2*time.Second {
			t.Fatalf("cleanup took %v, want 2s", elapsed)
		}
		if len(started) != 2 {
			t.Fatalf("unsubscribe requests = %d, want two", len(started))
		}
		first, second := <-started, <-started
		if first.sid == second.sid || !first.at.Equal(start) || !second.at.Equal(start) {
			t.Fatalf("unsubscribe requests did not start together: %+v %+v", first, second)
		}
	})
}

func watchSubscriptionsForTest(transport roundTripperFunc) *watchSubscriptions {
	c := &sonos.Client{IP: "192.0.2.1", HTTP: &http.Client{Transport: transport}}
	return newWatchSubscriptions(c, "http://127.0.0.1/notify")
}
