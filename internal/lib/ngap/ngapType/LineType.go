package ngapType

import "github.com/TOSSI-Foundation/tossi-nef/internal/lib/aper"

// Need to import "internal/lib/aper" if it uses "aper"

const ( /* Enum Type */
	LineTypePresentDsl aper.Enumerated = 0
	LineTypePresentPon aper.Enumerated = 1
)

type LineType struct {
	Value aper.Enumerated `aper:"valueExt,valueLB:0,valueUB:1"`
}
