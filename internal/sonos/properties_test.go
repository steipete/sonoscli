package sonos

import (
	"strings"
	"testing"
)

func TestGetHouseholdID(t *testing.T) {
	t.Parallel()
	for _, value := range []string{" Sonos_ABC ", "   "} {
		c := speakerWithSOAP(t, controlDeviceProperties, urnDeviceProperties, soapExchange{"GetHouseholdID", "", "<CurrentHouseholdID>" + value + "</CurrentHouseholdID>"})
		hh, err := c.GetHouseholdID(t.Context())
		want := strings.TrimSpace(value)
		if (err != nil) != (want == "") || hh != want {
			t.Errorf("household %q: %q, %v", value, hh, err)
		}
	}
}

func TestClientGetString(t *testing.T) {
	t.Parallel()
	c := speakerWithSOAP(t, controlSystemProperties, urnSystemProperties, soapExchange{"GetString", "<VariableName>R_TrialZPSerial</VariableName>", "<StringValue>  hello  </StringValue>"})
	if _, err := c.GetString(t.Context(), "   "); err == nil {
		t.Fatal("expected error for empty variableName")
	}
	if v, err := c.GetString(t.Context(), "  R_TrialZPSerial  "); err != nil || v != "hello" {
		t.Fatalf("GetString = %q, %v", v, err)
	}
}
