package processor

import (
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi/consumer"
	"github.com/TOSSI-Foundation/tossi-nef/internal/sbi/notifier"
	"github.com/TOSSI-Foundation/tossi-nef/pkg/app"
)

type nef interface {
	app.App

	Consumer() *consumer.Consumer
	Notifier() *notifier.Notifier
}

type Processor struct {
	nef
}

type HandlerResponse struct {
	Status  int
	Headers map[string][]string
	Body    interface{}
}

func NewProcessor(nef nef) (*Processor, error) {
	handler := &Processor{
		nef: nef,
	}

	return handler, nil
}

func addLocationheader(header map[string][]string, location string) {
	locations := header["Location"]
	if locations == nil {
		header["Location"] = []string{location}
	} else {
		header["Location"] = append(locations, location)
	}
}
