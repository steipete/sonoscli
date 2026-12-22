package sonos

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
)

type MusicServiceAuthType string

const (
	MusicServiceAuthAnonymous  MusicServiceAuthType = "Anonymous"
	MusicServiceAuthUserID     MusicServiceAuthType = "UserId"
	MusicServiceAuthDeviceLink MusicServiceAuthType = "DeviceLink"
	MusicServiceAuthAppLink    MusicServiceAuthType = "AppLink"
)

type MusicServiceDescriptor struct {
	ID                 string               `json:"id"`
	Name               string               `json:"name"`
	Version            string               `json:"version"`
	URI                string               `json:"uri"`
	SecureURI          string               `json:"secureUri"`
	Capabilities       string               `json:"capabilities"`
	ContainerType      string               `json:"containerType"`
	Auth               MusicServiceAuthType `json:"auth"`
	ServiceType        string               `json:"serviceType"`
	PresentationMapURI string               `json:"presentationMapUri,omitempty"`
	StringsURI         string               `json:"stringsUri,omitempty"`
	ManifestURI        string               `json:"manifestUri,omitempty"`
}

func (c *Client) ListAvailableServices(ctx context.Context) ([]MusicServiceDescriptor, error) {
	resp, err := c.soapCall(ctx, controlMusicServices, urnMusicServices, "ListAvailableServices")
	if err != nil {
		return nil, err
	}
	xmlPayload := strings.TrimSpace(resp["AvailableServiceDescriptorList"])
	if xmlPayload == "" {
		return nil, errors.New("missing AvailableServiceDescriptorList in response")
	}
	return parseServiceDescriptorListXML(xmlPayload)
}

type servicesEnvelope struct {
	Services []serviceElement `xml:"Service"`
}

type serviceElement struct {
	ID            string `xml:"Id,attr"`
	Name          string `xml:"Name,attr"`
	Version       string `xml:"Version,attr"`
	URI           string `xml:"Uri,attr"`
	SecureURI     string `xml:"SecureUri,attr"`
	ContainerType string `xml:"ContainerType,attr"`
	Capabilities  string `xml:"Capabilities,attr"`

	Policy struct {
		Auth string `xml:"Auth,attr"`
	} `xml:"Policy"`

	Presentation struct {
		Strings struct {
			URI string `xml:"Uri,attr"`
		} `xml:"Strings"`
		PresentationMap struct {
			URI string `xml:"Uri,attr"`
		} `xml:"PresentationMap"`
	} `xml:"Presentation"`

	Manifest struct {
		URI string `xml:"Uri,attr"`
	} `xml:"Manifest"`
}

func parseServiceDescriptorListXML(payload string) ([]MusicServiceDescriptor, error) {
	var env servicesEnvelope
	if err := xml.Unmarshal([]byte(payload), &env); err != nil {
		return nil, err
	}
	out := make([]MusicServiceDescriptor, 0, len(env.Services))
	for _, s := range env.Services {
		id := strings.TrimSpace(s.ID)
		if id == "" {
			continue
		}
		d := MusicServiceDescriptor{
			ID:                 id,
			Name:               cmp.Or(strings.TrimSpace(s.Name), "Service "+id),
			Version:            strings.TrimSpace(s.Version),
			URI:                strings.TrimSpace(s.URI),
			SecureURI:          strings.TrimSpace(s.SecureURI),
			Capabilities:       strings.TrimSpace(s.Capabilities),
			ContainerType:      strings.TrimSpace(s.ContainerType),
			Auth:               cmp.Or(MusicServiceAuthType(strings.TrimSpace(s.Policy.Auth)), MusicServiceAuthAnonymous),
			ServiceType:        serviceTypeForID(id),
			PresentationMapURI: strings.TrimSpace(s.Presentation.PresentationMap.URI),
			StringsURI:         strings.TrimSpace(s.Presentation.Strings.URI),
			ManifestURI:        strings.TrimSpace(s.Manifest.URI),
		}

		out = append(out, d)
	}
	return out, nil
}

func serviceTypeForID(id string) string {
	n, err := strconv.Atoi(id)
	if err != nil {
		return ""
	}
	return strconv.Itoa(n*256 + 7)
}
