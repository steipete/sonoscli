package sonos

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type UPnPError struct {
	Code        string `xml:"errorCode"`
	Description string `xml:"errorDescription"`
}

func (e *UPnPError) Error() string {
	if e.Description == "" {
		return "upnp error " + e.Code
	}
	return fmt.Sprintf("upnp error %s: %s", e.Code, e.Description)
}

type soapArg struct{ name, value string }

func soapBool(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func newSOAPRequest(ctx context.Context, endpoint, namespace, action, header string, args []soapArg) (*http.Request, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">`)
	tag, xmlns := "u:"+action, "xmlns:u"
	if header != "" {
		b.WriteString("<s:Header>" + header + "</s:Header>")
		tag, xmlns = action, "xmlns"
	}
	fmt.Fprintf(&b, `<s:Body><%s %s="%s">`, tag, xmlns, xmlEscapeText(namespace))
	// Some SMAPI servers require arguments in WSDL order.
	for _, arg := range args {
		fmt.Fprintf(&b, "<%s>%s</%s>", arg.name, xmlEscapeText(arg.value), arg.name)
	}
	b.WriteString("</" + tag + "></s:Body></s:Envelope>")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(b.String()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", strconv.Quote(namespace+"#"+action))
	return req, nil
}

func (c *Client) soapCall(ctx context.Context, controlPath, serviceURN, action string, args ...soapArg) (map[string]string, error) {
	endpointURL := c.baseURL() + controlPath
	readOnly := strings.HasPrefix(action, "Get") || strings.HasPrefix(action, "Browse") || strings.HasPrefix(action, "List")
	req, err := newSOAPRequest(ctx, endpointURL, serviceURN, action, "", args)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	slog.Debug("soap: request", "action", action, "endpoint", endpointURL)
	resp, err := c.doRequest(req, readOnly)
	if err != nil {
		slog.Debug("soap: request failed", "action", action, "endpoint", endpointURL, "elapsed", time.Since(start).String(), "err", err.Error()) //nolint:gosec // Debug log for local device endpoint diagnostics.
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		if !readOnly && isTimeoutLike(err) {
			return nil, actionMayHaveBeenApplied(err)
		}
		return nil, err
	}
	slog.Debug("soap: response", "action", action, "endpoint", endpointURL, "status", resp.StatusCode, "bytes", len(raw), "elapsed", time.Since(start).String()) //nolint:gosec // Debug log for local device endpoint diagnostics.

	if resp.StatusCode == http.StatusOK {
		return parseSOAPResponse(raw)
	}
	if resp.StatusCode == http.StatusInternalServerError {
		if upnpErr, ok := parseUPnPError(raw); ok {
			return nil, upnpErr
		}
	}
	return nil, fmt.Errorf("soap http %s", resp.Status)
}

func parseSOAPResponse(raw []byte) (map[string]string, error) {
	var env struct {
		Body struct {
			Responses []struct {
				Values []struct {
					XMLName xml.Name
					Text    string `xml:",chardata"`
				} `xml:",any"`
			} `xml:",any"`
		} `xml:"http://schemas.xmlsoap.org/soap/envelope/ Body"`
	}
	// Speakers can acknowledge a successful action with an empty HTTP 200.
	if err := xml.Unmarshal(raw, &env); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	out := map[string]string{}
	for _, response := range env.Body.Responses {
		for _, v := range response.Values {
			out[v.XMLName.Local] = v.Text
		}
	}
	return out, nil
}

func parseUPnPError(raw []byte) (*UPnPError, bool) {
	var e UPnPError
	err := decodeFirst(raw, "UPnPError", &e)
	e.Code = strings.TrimSpace(e.Code)
	e.Description = strings.TrimSpace(e.Description)
	return &e, err == nil && (e.Code != "" || e.Description != "")
}

type soapContent struct {
	out   any
	found bool
}

// A SMAPI response uses only the first child of the SOAP body.
func (c *soapContent) UnmarshalXML(dec *xml.Decoder, start xml.StartElement) error {
	if c.found {
		return dec.Skip()
	}
	c.found = true
	return dec.DecodeElement(c.out, &start)
}

func decodeSOAPBody(raw []byte, out any) error {
	var env struct {
		Body struct {
			Content soapContent `xml:",any"`
		} `xml:"http://schemas.xmlsoap.org/soap/envelope/ Body"`
	}
	env.Body.Content.out = out
	if err := xml.Unmarshal(raw, &env); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if !env.Body.Content.found {
		return errors.New("missing soap body content")
	}
	return nil
}
