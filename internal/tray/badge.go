package tray

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
)

var (
	errInvalidICO = errors.New("invalid or unsupported ICO image")
)

// GenerateBadgedICO creates a single-frame 32x32 PNG-backed ICO with a count badge.
func GenerateBadgedICO(baseICO []byte, activeCount, criticalCount int) ([]byte, error) {
	if activeCount <= 0 {
		return baseICO, nil
	}
	baseImage, err := decodeICOFrame(baseICO)
	if err != nil {
		return nil, err
	}
	icon := resizeNearest(baseImage, 32, 32)
	drawBadge(icon, criticalCount > 0)

	var pngData bytes.Buffer
	if err := png.Encode(&pngData, icon); err != nil {
		return nil, fmt.Errorf("encode badged tray icon: %w", err)
	}
	frame := pngData.Bytes()
	result := make([]byte, 22+len(frame))
	binary.LittleEndian.PutUint16(result[0:2], 0)
	binary.LittleEndian.PutUint16(result[2:4], 1)
	binary.LittleEndian.PutUint16(result[4:6], 1)
	result[6] = 32
	result[7] = 32
	binary.LittleEndian.PutUint16(result[10:12], 1)
	binary.LittleEndian.PutUint16(result[12:14], 32)
	binary.LittleEndian.PutUint32(result[14:18], uint32(len(frame)))
	binary.LittleEndian.PutUint32(result[18:22], 22)
	copy(result[22:], frame)
	return result, nil
}

func decodeICOFrame(data []byte) (image.Image, error) {
	if len(data) < 6 || binary.LittleEndian.Uint16(data[0:2]) != 0 ||
		binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil, errInvalidICO
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count == 0 || len(data) < 6+count*16 {
		return nil, errInvalidICO
	}

	bestIndex, bestSize := -1, -1
	for i := 0; i < count; i++ {
		entry := data[6+i*16 : 6+(i+1)*16]
		width, height := int(entry[0]), int(entry[1])
		if width == 0 {
			width = 256
		}
		if height == 0 {
			height = 256
		}
		size := width
		if height < width {
			size = height
		}
		if size > bestSize {
			bestIndex, bestSize = i, size
		}
	}
	entry := data[6+bestIndex*16 : 6+(bestIndex+1)*16]
	length := int(binary.LittleEndian.Uint32(entry[8:12]))
	offset := int(binary.LittleEndian.Uint32(entry[12:16]))
	if length <= 0 || offset < 0 || offset > len(data) || length > len(data)-offset {
		return nil, errInvalidICO
	}
	frame := data[offset : offset+length]
	if len(frame) >= 8 && bytes.Equal(frame[:8], []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		decoded, err := png.Decode(bytes.NewReader(frame))
		if err != nil {
			return nil, fmt.Errorf("decode PNG tray icon frame: %w", err)
		}
		return decoded, nil
	}
	return decodeDIB(frame)
}

func decodeDIB(data []byte) (*image.RGBA, error) {
	if len(data) < 40 {
		return nil, errInvalidICO
	}
	headerSize := int(binary.LittleEndian.Uint32(data[0:4]))
	if headerSize < 40 || headerSize > len(data) {
		return nil, errInvalidICO
	}
	width := int(int32(binary.LittleEndian.Uint32(data[4:8])))
	rawHeight := int(int32(binary.LittleEndian.Uint32(data[8:12])))
	planes := binary.LittleEndian.Uint16(data[12:14])
	bitsPerPixel := binary.LittleEndian.Uint16(data[14:16])
	compression := binary.LittleEndian.Uint32(data[16:20])
	if width <= 0 || rawHeight == 0 || planes != 1 || compression != 0 ||
		(bitsPerPixel != 24 && bitsPerPixel != 32) {
		return nil, errInvalidICO
	}
	topDown := rawHeight < 0
	height := rawHeight
	if height < 0 {
		height = -height
	}
	if height%2 != 0 {
		return nil, errInvalidICO
	}
	height /= 2
	if height <= 0 {
		return nil, errInvalidICO
	}
	bytesPerPixel := int(bitsPerPixel / 8)
	rowStride := (width*bytesPerPixel + 3) &^ 3
	pixelBytes := rowStride * height
	pixelOffset := headerSize
	if pixelOffset > len(data) || pixelBytes > len(data)-pixelOffset {
		return nil, errInvalidICO
	}
	maskOffset := pixelOffset + pixelBytes
	maskStride := ((width + 31) / 32) * 4
	hasMask := maskOffset <= len(data) && maskStride*height <= len(data)-maskOffset

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	hasAlpha := false
	for y := 0; y < height; y++ {
		srcY := height - 1 - y
		if topDown {
			srcY = y
		}
		row := data[pixelOffset+srcY*rowStride:]
		for x := 0; x < width; x++ {
			pixel := row[x*bytesPerPixel : x*bytesPerPixel+bytesPerPixel]
			a := uint8(255)
			if bitsPerPixel == 32 {
				a = pixel[3]
				if a != 0 {
					hasAlpha = true
				}
			}
			img.SetRGBA(x, y, color.RGBA{R: pixel[2], G: pixel[1], B: pixel[0], A: a})
		}
	}
	for y := 0; y < height; y++ {
		srcY := height - 1 - y
		if topDown {
			srcY = y
		}
		for x := 0; x < width; x++ {
			pixel := img.RGBAAt(x, y)
			if bitsPerPixel == 32 && hasAlpha {
				continue
			}
			if hasMask && data[maskOffset+srcY*maskStride+x/8]&(0x80>>uint(x&7)) != 0 {
				pixel.A = 0
				img.SetRGBA(x, y, pixel)
			}
		}
	}
	return img, nil
}

func resizeNearest(src image.Image, width, height int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	bounds := src.Bounds()
	for y := 0; y < height; y++ {
		sy := bounds.Min.Y + y*bounds.Dy()/height
		for x := 0; x < width; x++ {
			sx := bounds.Min.X + x*bounds.Dx()/width
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

func drawBadge(img *image.RGBA, critical bool) {
	badgeColor := color.RGBA{R: 59, G: 130, B: 246, A: 255}
	if critical {
		badgeColor = color.RGBA{R: 239, G: 68, B: 68, A: 255}
	}
	const centerX, centerY, radius = 24, 24, 7
	for y := centerY - radius; y <= centerY+radius; y++ {
		for x := centerX - radius; x <= centerX+radius; x++ {
			dx, dy := x-centerX, y-centerY
			distance := dx*dx + dy*dy
			switch {
			case distance <= radius*radius:
				c := color.RGBA{R: 17, G: 24, B: 39, A: 255}
				if distance <= 36 {
					c = color.RGBA{R: 255, G: 255, B: 255, A: 255}
				}
				if distance <= 25 {
					c = badgeColor
				}
				img.SetRGBA(x, y, c)
			}
		}
	}
}
