package ngapType

// Need to import "internal/lib/aper" if it uses "aper"

type UserLocationInformationTWIF struct { /* Sequence Type (Extensible) */
	TWAPID       TWAPID
	IPAddress    TransportLayerAddress
	PortNumber   *PortNumber                                                  `aper:"optional"`
	IEExtensions *ProtocolExtensionContainerUserLocationInformationTWIFExtIEs `aper:"optional"`
}
