package application

import (
	"bytes"
	"image"

	machinecore "github.com/mirusu400/aram-core/core"
)

var _ machinecore.VideoPresentationMachine = (*gnex32Machine)(nil)

// FramePresentation returns an immutable GNEX32 frame and a content sequence.
// Repeated guest Flush calls with identical pixels retain the same sequence.
func (m *gnex32Machine) FramePresentation() (image.Image, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.framePresentationLocked()
}

// VideoPresentation anchors the current immutable frame to the same guest clock
// and discontinuity generation used by DrainAudio.
func (m *gnex32Machine) VideoPresentation() machinecore.VideoPresentation {
	m.mu.Lock()
	defer m.mu.Unlock()
	frame, sequence := m.framePresentationLocked()
	guestNS := int64(0)
	if m.runtime != nil {
		guestNS = int64(m.runtime.AudioTime())
	}
	return machinecore.VideoPresentation{
		Image:      frame,
		Sequence:   sequence,
		GuestNS:    guestNS,
		Generation: m.audioGeneration,
	}
}

// The display keeps published pixels immutable. Multiple guest flushes between
// polls may return to the same pixels in a different buffer.
func (m *gnex32Machine) framePresentationLocked() (image.Image, uint64) {
	if m.runtime == nil {
		return nil, 0
	}
	frame, _ := m.runtime.Frame().(*image.RGBA)
	if frame == nil {
		return nil, 0
	}
	previous := m.presentation.image
	if previous == frame || (previous != nil && previous.Bounds() == frame.Bounds() &&
		bytes.Equal(previous.Pix, frame.Pix)) {
		return previous, m.presentation.sequence
	}
	m.presentation.image = frame
	m.presentation.sequence++
	return m.presentation.image, m.presentation.sequence
}
