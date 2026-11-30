package main

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Protocol int

const (
	ProtocolAuto Protocol = iota
	ProtocolSixel
	ProtocolKitty
	ProtocolITerm2
)

// beginFrame starts an atomic screen update using the synchronized output
// mode so every redraw appears on screen in one step without flicker. Nested
// calls are transparent.
//
// beginFrame 使用同步输出模式开始一次原子屏幕更新，使每次重绘一次性上屏，
// 不产生闪烁。嵌套调用是透明的。
func (a *App) beginFrame() {
	if a.frameDepth == 0 {
		fmt.Print("\x1b[?2026h")
	}
	a.frameDepth++
}

// endFrame finishes an atomic screen update and flushes it at the outermost level.
//
// endFrame 结束一次原子屏幕更新，在最外层时上屏。
func (a *App) endFrame() {
	if a.frameDepth == 0 {
		return
	}
	a.frameDepth--
	if a.frameDepth == 0 {
		fmt.Print("\x1b[?2026l")
	}
}

var kittyImageID uint32 = uint32(os.Getpid()<<16) + uint32(time.Now().UnixMicro()&0xFFFF)

var kittyZlibPool = sync.Pool{
	New: func() any {
		w, _ := zlib.NewWriterLevel(nil, zlib.BestSpeed)
		return w
	},
}

var kittyCompressPool = sync.Pool{
	New: func() any {
		return new(bytes.Buffer)
	},
}

var kittyBase64Pool = sync.Pool{
	New: func() any {
		buf := make([]byte, 128*1024)
		return &buf
	},
}

func DetectTerminalProtocol() Protocol {
	if GlobalConfig != nil && GlobalConfig.App.ImageProtocol != "" {
		switch strings.ToLower(GlobalConfig.App.ImageProtocol) {
		case "auto":
		case "kitty":
			return ProtocolKitty
		case "sixel":
			return ProtocolSixel
		case "iterm2":
			return ProtocolITerm2
		}
	}

	termProgram := os.Getenv("TERM_PROGRAM")
	termName := strings.ToLower(os.Getenv("TERM"))

	if os.Getenv("KITTY_WINDOW_ID") != "" {
		return ProtocolKitty
	}
	if strings.Contains(termName, "kitty") {
		return ProtocolKitty
	}
	if termProgram == "WezTerm" || termProgram == "ghostty" || termProgram == "rio" {
		return ProtocolKitty
	}
	if os.Getenv("WEZTERM_EXECUTABLE") != "" {
		return ProtocolKitty
	}

	if termProgram == "iTerm.app" {
		return ProtocolITerm2
	}

	sixelTerms := []string{"sixel", "mlterm", "foot", "contour", "xterm-sixel", "yaft-256color"}
	for _, t := range sixelTerms {
		if strings.Contains(termName, t) {
			return ProtocolSixel
		}
	}
	if termProgram == "foot" || termProgram == "contour" || termProgram == "mintty" || termProgram == "RLogin" {
		return ProtocolSixel
	}

	return ProtocolSixel
}

func RenderImage(img image.Image, widthChars, heightChars int) error {
	return renderImageTo(os.Stdout, img, widthChars, heightChars, false)
}

// renderImageTo encodes one image for the detected protocol into w. It is the
// buffered variant of RenderImage used when the sequence is cached instead of
// written straight to the terminal. uniform selects the shared uniform
// palette for sixel output; other protocols ignore it.
//
// renderImageTo 把一个图像按检测到的协议编码进 w。它是 RenderImage 的缓冲变体，
// 用于缓存序列而非直接写入终端。uniform 为 sixel 输出选择共享均匀色表，
// 其他协议忽略该参数。
func renderImageTo(w io.Writer, img image.Image, widthChars, heightChars int, uniform bool) error {
	protocol := DetectTerminalProtocol()

	switch protocol {
	case ProtocolKitty:
		return renderKittyImage(w, img, widthChars, heightChars)
	case ProtocolITerm2:
		return renderITerm2Image(w, img, widthChars, heightChars)
	case ProtocolSixel:
		return renderSixelImage(w, img, uniform)
	default:
		return renderSixelImage(w, img, uniform)
	}
}

func renderKittyImage(w io.Writer, img image.Image, widthChars, heightChars int) error {
	bounds := img.Bounds()
	pixelWidth := bounds.Dx()
	pixelHeight := bounds.Dy()

	imageID := atomic.AddUint32(&kittyImageID, 1)

	rgbaImg := image.NewRGBA(bounds)
	draw.Draw(rgbaImg, rgbaImg.Bounds(), img, bounds.Min, draw.Src)

	data := rgbaImg.Pix

	var compressed bool
	var compressedData []byte
	if len(data) > 1024 {
		buf := kittyCompressPool.Get().(*bytes.Buffer)
		buf.Reset()
		w := kittyZlibPool.Get().(*zlib.Writer)
		w.Reset(buf)
		w.Write(data)
		w.Close()
		compressedData = make([]byte, buf.Len())
		copy(compressedData, buf.Bytes())
		kittyZlibPool.Put(w)
		kittyCompressPool.Put(buf)
		compressed = true
	} else {
		compressedData = data
	}

	encLen := base64.StdEncoding.EncodedLen(len(compressedData))
	base64RawPtr := kittyBase64Pool.Get().(*[]byte)
	base64Raw := *base64RawPtr
	if cap(base64Raw) < encLen {
		base64Raw = make([]byte, encLen)
		*base64RawPtr = base64Raw
	}
	base64Buf := base64Raw[:encLen]
	base64.StdEncoding.Encode(base64Buf, compressedData)

	var geom string
	if widthChars > 0 && heightChars > 0 {
		geom = fmt.Sprintf(",c=%d,r=%d", widthChars, heightChars)
	}
	var control string
	if compressed {
		control = fmt.Sprintf("a=T,f=32,i=%d,s=%d,v=%d%s,q=2,o=z",
			imageID, pixelWidth, pixelHeight, geom)
	} else {
		control = fmt.Sprintf("a=T,f=32,i=%d,s=%d,v=%d%s,q=2",
			imageID, pixelWidth, pixelHeight, geom)
	}

	inTmux := os.Getenv("TMUX") != ""

	chunkSize := 4096
	first := true

	for i := 0; i < encLen; i += chunkSize {
		end := min(i+chunkSize, encLen)

		chunk := base64Buf[i:end]
		var chunkSequence string

		if first {
			first = false
			if end < encLen {
				chunkSequence = fmt.Sprintf("\x1b_G%s,m=1;%s\x1b\\", control, chunk)
			} else {
				chunkSequence = fmt.Sprintf("\x1b_G%s;%s\x1b\\", control, chunk)
			}
		} else {
			if end < encLen {
				chunkSequence = fmt.Sprintf("\x1b_Gm=1,q=2;%s\x1b\\", chunk)
			} else {
				chunkSequence = fmt.Sprintf("\x1b_Gm=0,q=2;%s\x1b\\", chunk)
			}
		}

		if inTmux {
			chunkSequence = "\x1bPtmux;" + strings.ReplaceAll(chunkSequence, "\x1b", "\x1b\x1b") + "\x1b\\"
		}

		if _, err := io.WriteString(w, chunkSequence); err != nil {
			kittyBase64Pool.Put(base64RawPtr)
			return fmt.Errorf("failed to write kitty image data: %v\n\n无法写入 kitty 图像数据: %v", err, err)
		}
	}

	kittyBase64Pool.Put(base64RawPtr)
	return nil
}

func renderITerm2Image(w io.Writer, img image.Image, widthChars, heightChars int) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return fmt.Errorf("failed to encode PNG: %v\n\n无法编码 PNG: %v", err, err)
	}

	encoded := base64.StdEncoding.EncodeToString(buf.Bytes())

	var size string
	if widthChars > 0 && heightChars > 0 {
		size = fmt.Sprintf("width=%d;height=%d", widthChars, heightChars)
	} else {
		size = fmt.Sprintf("width=%dpx;height=%dpx", img.Bounds().Dx(), img.Bounds().Dy())
	}

	sequence := fmt.Sprintf("\x1b]1337;File=inline=1;%s:%s\x07",
		size, encoded)

	if os.Getenv("TMUX") != "" {
		sequence = "\x1bPtmux;" + strings.ReplaceAll(sequence, "\x1b", "\x1b\x1b") + "\x1b\\"
	}

	if _, err := io.WriteString(w, sequence); err != nil {
		return fmt.Errorf("failed to write iTerm2 image data: %v\n\n无法写入 iTerm2 图像数据: %v", err, err)
	}

	return nil
}

func renderSixelImage(w io.Writer, img image.Image, uniform bool) error {
	enc := NewEncoder(w)
	enc.Uniform = uniform
	return enc.Encode(img)
}
