package sonos

import (
	"testing"
)

func TestBrowse(t *testing.T) {
	t.Parallel()

	c := speakerWithSOAP(t, controlContentDirectory, urnContentDirectory, soapExchange{
		"Browse",
		"<ObjectID>FV:2</ObjectID><BrowseFlag>BrowseDirectChildren</BrowseFlag><Filter>*</Filter><StartingIndex>0</StartingIndex><RequestedCount>100</RequestedCount><SortCriteria></SortCriteria>",
		"<Result>&lt;DIDL-Lite/&gt;</Result><NumberReturned>1</NumberReturned><TotalMatches>10</TotalMatches><UpdateID>7</UpdateID>",
	})
	br, err := c.Browse(t.Context(), "FV:2", 0, 100)
	if err != nil {
		t.Fatalf("Browse: %v", err)
	}
	if br.NumberReturned != 1 || br.TotalMatches != 10 || br.UpdateID != 7 {
		t.Fatalf("unexpected browse response: %+v", br)
	}
	if br.Result == "" {
		t.Fatalf("expected Result")
	}
}
