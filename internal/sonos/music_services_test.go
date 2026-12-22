package sonos

import (
	"strings"
	"testing"
)

func TestListAvailableServices(t *testing.T) {
	t.Parallel()

	servicesXML := `<Services SchemaVersion="1">
  <Service Id="2311" Name="Spotify" Version="1.1" Uri="http://example" SecureUri="https://example" ContainerType="MService" Capabilities="513">
    <Policy Auth="DeviceLink" />
    <Presentation>
      <PresentationMap Version="2" Uri="https://pmap" />
      <Strings Version="1" Uri="https://strings" />
    </Presentation>
  </Service>
</Services>`
	escaped := strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(servicesXML)

	c := speakerWithSOAP(t, controlMusicServices, urnMusicServices, soapExchange{"ListAvailableServices", "", "<AvailableServiceDescriptorList>" + escaped + "</AvailableServiceDescriptorList>"})
	services, err := c.ListAvailableServices(t.Context())
	if err != nil {
		t.Fatalf("ListAvailableServices: %v", err)
	}
	if len(services) != 1 {
		t.Fatalf("len: %d", len(services))
	}
	if services[0].Name != "Spotify" || services[0].ID != "2311" || services[0].Auth != MusicServiceAuthDeviceLink {
		t.Fatalf("unexpected service: %+v", services[0])
	}
	// 2311*256+7
	if services[0].ServiceType != "591623" {
		t.Fatalf("ServiceType: %q", services[0].ServiceType)
	}
}

func TestListAvailableServices_MissingPayloadErrors(t *testing.T) {
	t.Parallel()

	c := speakerWithSOAP(t, controlMusicServices, urnMusicServices, soapExchange{"ListAvailableServices", "", "<AvailableServiceDescriptorList>   </AvailableServiceDescriptorList>"})
	if _, err := c.ListAvailableServices(t.Context()); err == nil {
		t.Fatalf("expected error")
	}
}
