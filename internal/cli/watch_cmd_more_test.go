package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

func TestWatchNotifyRejectsOversizedBodies(t *testing.T) {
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
		if err := subs.start(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer subs.close()
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if want := []time.Duration{5 * time.Second, 7 * time.Second}; !slices.Equal(renewals, want) {
			t.Fatalf("renewed at %v, want %v", renewals, want)
		}
	})
}

func TestWatchRecoversSubscription(t *testing.T) {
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
				if err := subs.start(context.Background()); err != nil {
					t.Fatal(err)
				}
				time.Sleep(3 * time.Minute)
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
		if err := subs.start(context.Background()); err != nil {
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
	c := &sonos.Client{IP: "127.0.0.1", HTTP: &http.Client{Transport: transport}}
	return newWatchSubscriptions(c, "http://127.0.0.1/notify")
}
