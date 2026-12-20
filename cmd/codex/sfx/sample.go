package sfx

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pubkey-quest/types"
)

// renderSample loads a recording (types.SfxSample): a mono 8- or 16-bit PCM
// WAV, cut to Start–End and brought to synthRate.
func renderSample(dir string, s types.SfxSample) ([]float64, error) {
	if s.File == "" || strings.ContainsAny(s.File, `/\`) {
		return nil, fmt.Errorf("sample file must be a plain name in %s", dir)
	}
	if s.Source == "" || s.License != "CC0" {
		return nil, fmt.Errorf("sample %s needs its source and a CC0 license", s.File)
	}
	b, err := os.ReadFile(filepath.Join(dir, s.File))
	if err != nil {
		return nil, err
	}
	pcm, rate, err := decodeWAV(b)
	if err != nil {
		return nil, fmt.Errorf("sample %s: %v", s.File, err)
	}
	from, to := int(s.Start*float64(rate)), len(pcm)
	if s.End > 0 && int(s.End*float64(rate)) < to {
		to = int(s.End * float64(rate))
	}
	if from >= to {
		return nil, fmt.Errorf("sample %s: start is past its end", s.File)
	}
	return stretch(pcm[from:to], float64(rate)/synthRate), nil
}

// decodeWAV reads a mono PCM WAV (8-bit unsigned or 16-bit) into -1..1.
func decodeWAV(b []byte) ([]float64, int, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, fmt.Errorf("not a WAV")
	}
	var rate, bits, channels int
	for p := 12; p+8 <= len(b); {
		id, size := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:p+8]))
		body := b[p+8 : min(len(b), p+8+size)]
		switch id {
		case "fmt ":
			if len(body) < 16 || binary.LittleEndian.Uint16(body[0:2]) != 1 {
				return nil, 0, fmt.Errorf("not plain PCM")
			}
			channels = int(binary.LittleEndian.Uint16(body[2:4]))
			rate = int(binary.LittleEndian.Uint32(body[4:8]))
			bits = int(binary.LittleEndian.Uint16(body[14:16]))
		case "data":
			if channels != 1 || (bits != 8 && bits != 16) {
				return nil, 0, fmt.Errorf("want mono 8- or 16-bit, got %d channels, %d bits", channels, bits)
			}
			var out []float64
			if bits == 16 {
				for i := 0; i+1 < len(body); i += 2 {
					out = append(out, float64(int16(binary.LittleEndian.Uint16(body[i:])))/32768)
				}
			} else {
				for _, v := range body {
					out = append(out, (float64(v)-128)/128)
				}
			}
			return out, rate, nil
		}
		p += 8 + size + size%2
	}
	return nil, 0, fmt.Errorf("no data chunk")
}
