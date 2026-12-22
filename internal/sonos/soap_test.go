package sonos

import (
	"io"
	"strings"
	"testing"
)

func TestSOAPArgumentOrder(t *testing.T) {
	t.Parallel()
	req, err := newSOAPRequest(t.Context(), "http://127.0.0.1/", urnAVTransport, "Seek", "", []soapArg{{"InstanceID", "0"}, {"Unit", "REL_TIME"}, {"Target", "0:00:00"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = req.Body.Close() }()
	body, err := io.ReadAll(req.Body)
	if err != nil || !strings.Contains(string(body), "<InstanceID>0</InstanceID><Unit>REL_TIME</Unit><Target>0:00:00</Target>") {
		t.Fatalf("Seek body %s, error %v", body, err)
	}
}

func TestSOAPEmptyAndTruncated(t *testing.T) {
	t.Parallel()
	if values, err := parseSOAPResponse(nil); err != nil || len(values) != 0 {
		t.Fatalf("empty acknowledgment: %v, %v", values, err)
	}
	for _, raw := range []string{`<s:Envelope>`, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Response/></s:Body>`} {
		if _, err := parseSOAPResponse([]byte(raw)); err == nil {
			t.Errorf("accepted truncated %s", raw)
		}
	}
}

func TestParseSOAPResponse(t *testing.T) {
	t.Parallel()
	raw := []byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <u:GetVolumeResponse xmlns:u="urn:schemas-upnp-org:service:RenderingControl:1">
      <CurrentVolume>25</CurrentVolume>
    </u:GetVolumeResponse>
  </s:Body>
</s:Envelope>`)

	out, err := parseSOAPResponse(raw)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if out["CurrentVolume"] != "25" {
		t.Fatalf("CurrentVolume: %q", out["CurrentVolume"])
	}
}

func TestParseUPnPError(t *testing.T) {
	t.Parallel()
	raw := []byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <s:Fault>
      <faultcode>s:Client</faultcode>
      <faultstring>UPnPError</faultstring>
      <detail>
        <UPnPError xmlns="urn:schemas-upnp-org:control-1-0">
          <errorCode>701</errorCode>
          <errorDescription>Transition not available</errorDescription>
        </UPnPError>
      </detail>
    </s:Fault>
  </s:Body>
</s:Envelope>`)

	e, ok := parseUPnPError(raw)
	if !ok {
		t.Fatalf("expected ok")
	}
	if e.Code != "701" {
		t.Fatalf("code: %q", e.Code)
	}
	if e.Description == "" {
		t.Fatalf("expected description")
	}
}

func TestUPnPErrorError(t *testing.T) {
	t.Parallel()
	if (&UPnPError{Code: "701"}).Error() != "upnp error 701" {
		t.Fatalf("unexpected error string")
	}
	if (&UPnPError{Code: "701", Description: "Transition not available"}).Error() != "upnp error 701: Transition not available" {
		t.Fatalf("unexpected error string with description")
	}
}

func TestDecodeSOAPBody(t *testing.T) {
	t.Parallel()
	const start = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header><title>ignore</title></s:Header><s:Body>`
	const end = `</s:Body></s:Envelope>`
	var out struct {
		Title string `xml:"title"`
	}
	payload := start + `<result xmlns="urn:music"><title>A &amp; B</title></result><other><title>ignore</title></other>` + end
	if err := decodeSOAPBody([]byte(payload), &out); err != nil || out.Title != "A & B" {
		t.Fatalf("title = %q, err = %v", out.Title, err)
	}
	for _, invalid := range []string{start + end, start + "<broken>" + end, "<Body><result/></Body>"} {
		if err := decodeSOAPBody([]byte(invalid), &out); err == nil {
			t.Errorf("accepted invalid response %q", invalid)
		}
	}
}
