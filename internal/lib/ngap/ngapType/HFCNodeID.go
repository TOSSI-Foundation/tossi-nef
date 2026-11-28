package ngapType

import "github.com/TOSSI-Foundation/tossi-nef/internal/lib/aper"

// Need to import "internal/lib/aper" if it uses "aper"

type HFCNodeID struct {
	Value aper.OctetString
}
