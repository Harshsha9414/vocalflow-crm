//go:build !cgo

package stt

import "errors"

func NewParakeet(string, int) (*Parakeet, error) {
	return nil, errors.New("stt: built without cgo; the local model is unavailable")
}

type Parakeet struct{}

func (p *Parakeet) Transcribe(context.Context, Request) (Result, error) {
	return Result{}, ErrUnavailable
}
func (p *Parakeet) Close() {}
