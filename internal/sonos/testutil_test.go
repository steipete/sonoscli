package sonos

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func httpResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

type soapExchange struct {
	action, args, result string
}

func speakerWithSOAP(t *testing.T, path, urn string, calls ...soapExchange) *Client {
	t.Helper()
	t.Cleanup(func() {
		if len(calls) > 0 {
			t.Errorf("missing SOAP action %s", calls[0].action)
		}
	})
	return &Client{IP: "192.0.2.1", HTTP: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if len(calls) == 0 {
			t.Fatalf("unexpected action %s", r.Header.Get("SOAPACTION"))
		}
		want := calls[0]
		calls = calls[1:]
		if r.Method != http.MethodPost || r.URL.Path != path || r.Header.Get("SOAPACTION") != strconv.Quote(urn+"#"+want.action) {
			t.Fatalf("unexpected request %s %s %v", r.Method, r.URL, r.Header)
		}
		body, err := ioReadAllLimit(r.Body, 1<<20)
		action := `<u:` + want.action + ` xmlns:u="` + urn + `">` + want.args + `</u:` + want.action + `>`
		if err != nil || !strings.Contains(string(body), action) {
			t.Fatalf("want %s, got %s, error %v", action, body, err)
		}
		return httpResponse(200, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:`+want.action+`Response xmlns:u="`+urn+`">`+want.result+`</u:`+want.action+`Response></s:Body></s:Envelope>`), nil
	})}}
}

const instanceArg = "<InstanceID>0</InstanceID>"

func ioReadAllLimit(r io.ReadCloser, limit int64) ([]byte, error) {
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, limit))
}
