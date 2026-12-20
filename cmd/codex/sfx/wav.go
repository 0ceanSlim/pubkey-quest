package sfx

import (
	"bytes"
	"encoding/binary"
	"math"
)

// resample brings a synthRate buffer down to rate by averaging each output
// sample's window (a box filter: enough to keep the noise from aliasing).
func resample(in []float64, rate int) []float64 {
	if rate >= synthRate || rate <= 0 {
		return in
	}
	ratio := float64(synthRate) / float64(rate)
	n := int(float64(len(in)) / ratio)
	out := make([]float64, n)
	for i := range out {
		a, b := int(float64(i)*ratio), int(float64(i+1)*ratio)
		if b > len(in) {
			b = len(in)
		}
		sum := 0.0
		for _, v := range in[a:b] {
			sum += v
		}
		if b > a {
			out[i] = sum / float64(b-a)
		}
	}
	return out
}

// normalize scales a buffer so its loudest sample sits at peak; a silent
// buffer is left alone. Playback volume comes from the manifest instead,
// so every file uses the full 8 bits.
func normalize(buf []float64, peak float64) {
	m := 0.0
	for _, v := range buf {
		m = math.Max(m, math.Abs(v))
	}
	if m < 1e-9 {
		return
	}
	k := peak / m
	for i := range buf {
		buf[i] *= k
	}
}

// encodeWAV writes mono PCM: 8-bit unsigned or 16-bit signed.
func encodeWAV(buf []float64, rate, bits int) []byte {
	bytesPer := bits / 8
	data := new(bytes.Buffer)
	for _, v := range buf {
		v = clamp1(v)
		if bits == 8 {
			data.WriteByte(uint8(math.Round(v*127) + 128))
		} else {
			binary.Write(data, binary.LittleEndian, int16(math.Round(v*32767)))
		}
	}
	out := new(bytes.Buffer)
	w := func(v any) { binary.Write(out, binary.LittleEndian, v) }
	out.WriteString("RIFF")
	w(uint32(36 + data.Len()))
	out.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1)) // PCM
	w(uint16(1)) // mono
	w(uint32(rate))
	w(uint32(rate * bytesPer))
	w(uint16(bytesPer))
	w(uint16(bits))
	out.WriteString("data")
	w(uint32(data.Len()))
	out.Write(data.Bytes())
	return out.Bytes()
}
