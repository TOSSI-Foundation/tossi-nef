package ngapType

// Need to import "github.com/TOSSI-Foundation/tossi-nef/internal/lib/aper" if it uses "aper"

/* Sequence of = 35, FULL Name = struct AdditionalDLUPTNLInformationForHOList */
/* AdditionalDLUPTNLInformationForHOItem */
type AdditionalDLUPTNLInformationForHOList struct {
	List []AdditionalDLUPTNLInformationForHOItem `aper:"valueExt,sizeLB:1,sizeUB:3"`
}
