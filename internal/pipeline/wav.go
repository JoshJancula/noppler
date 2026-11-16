package pipeline

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"

	"github.com/JoshJancula/noppler/internal/dsp"
)

// readWAV loads a PCM s16le WAV into float PCM.
func readWAV(path string) (dsp.PCM, error) {
	f, err := os.Open(path)
	if err != nil {
		return dsp.PCM{}, err
	}
	defer f.Close()

	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return dsp.PCM{}, err
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return dsp.PCM{}, fmt.Errorf("pipeline: not a WAV file")
	}

	var (
		sampleRate int
		channels   int
		bits       int
		data       []byte
	)
	for {
		var chunk [8]byte
		if _, err := io.ReadFull(f, chunk[:]); err != nil {
			if err == io.EOF {
				break
			}
			return dsp.PCM{}, err
		}
		id := string(chunk[0:4])
		size := binary.LittleEndian.Uint32(chunk[4:8])
		payload := make([]byte, size)
		if _, err := io.ReadFull(f, payload); err != nil {
			return dsp.PCM{}, err
		}
		if size%2 == 1 {
			_, _ = f.Seek(1, io.SeekCurrent)
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return dsp.PCM{}, fmt.Errorf("pipeline: short fmt chunk")
			}
			audioFormat := binary.LittleEndian.Uint16(payload[0:2])
			channels = int(binary.LittleEndian.Uint16(payload[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(payload[4:8]))
			bits = int(binary.LittleEndian.Uint16(payload[14:16]))
			if audioFormat != 1 {
				return dsp.PCM{}, fmt.Errorf("pipeline: unsupported WAV format %d", audioFormat)
			}
			if bits != 16 {
				return dsp.PCM{}, fmt.Errorf("pipeline: expected 16-bit PCM, got %d", bits)
			}
		case "data":
			data = payload
		}
	}
	if data == nil || sampleRate == 0 || channels == 0 {
		return dsp.PCM{}, fmt.Errorf("pipeline: incomplete WAV")
	}
	return dsp.FromInt16LE(sampleRate, channels, data)
}

// writeWAV writes float PCM as PCM s16le WAV.
func writeWAV(path string, p dsp.PCM) error {
	raw, err := dsp.ToInt16LE(p)
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	dataSize := uint32(len(raw))
	byteRate := uint32(p.SampleRate * p.Channels * 2)
	blockAlign := uint16(p.Channels * 2)
	riffSize := 36 + dataSize

	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], riffSize)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], uint16(p.Channels))
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(p.SampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], byteRate)
	binary.LittleEndian.PutUint16(hdr[32:34], blockAlign)
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataSize)

	if _, err := f.Write(hdr[:]); err != nil {
		return err
	}
	_, err = f.Write(raw)
	return err
}
