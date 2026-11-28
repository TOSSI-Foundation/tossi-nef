package ngapType

// Need to import "github.com/TOSSI-Foundation/tossi-nef/internal/lib/aper" if it uses "aper"

type BitRate struct {
	Value int64 `aper:"valueExt,valueLB:0,valueUB:4000000000000"`
}
