package ngapType

// Need to import "github.com/TOSSI-Foundation/tossi-nef/internal/lib/aper" if it uses "aper"

type PDUSessionAggregateMaximumBitRate struct {
	PDUSessionAggregateMaximumBitRateDL BitRate
	PDUSessionAggregateMaximumBitRateUL BitRate
	IEExtensions                        *ProtocolExtensionContainerPDUSessionAggregateMaximumBitRateExtIEs `aper:"optional"`
}
