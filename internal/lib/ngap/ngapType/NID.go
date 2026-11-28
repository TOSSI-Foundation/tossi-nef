package ngapType

import "github.com/TOSSI-Foundation/tossi-nef/internal/lib/aper"

type NID struct {
	Value aper.BitString `aper:"sizeLB:44,sizeUB:44"`
}
