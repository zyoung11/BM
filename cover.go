package main

import (
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nfnt/resize"
)

// coverCard is one cached cover render for the cover card name display mode:
// the image sequence, its width in cells and the cell size it was rendered for.
//
// coverCard 是封面卡片模式的一张缓存封面：图像序列、字符宽度与渲染时的
// 单元格尺寸。
type coverCard struct {
	seq          string
	dimSeq       string
	width        int
	cellW, cellH int
}

// coverCardKey identifies one cached cover render: the song path plus the
// palette mode of the terminal encoding.
//
// coverCardKey 标识一张缓存封面：歌曲路径加终端编码的色表模式。
type coverCardKey struct {
	path    string
	uniform bool
}

// folderCoverOf returns the cover image file placed inside one directory.
//
// folderCoverOf 返回放在一个目录内的封面图片文件。
func folderCoverOf(dir string) image.Image {
	return getFolderCoverImage(filepath.Join(dir, "_"))
}

// firstEmbeddedCover walks one directory tree and returns the embedded cover
// art picked by the configured folder cover mode: default order, newest
// modified song, or the library sort order. The selected sort puts songs in
// the playlist first.
//
// firstEmbeddedCover 遍历目录树，按配置的文件夹封面模式返回内嵌封面：
// 默认顺序、最新修改的歌曲，或媒体库排序顺序。选中排序时播放列表中的歌曲优先。
func (a *App) firstEmbeddedCover(dir string, sortMode int) image.Image {
	type songFile struct {
		path string
		mod  time.Time
	}
	var songs []songFile
	var walk func(string)
	walk = func(path string) {
		for _, libEntry := range readLibraryEntries(path) {
			entryPath := filepath.Join(path, libEntry.entry.Name())
			if libEntry.isDir {
				walk(entryPath)
				continue
			}
			songs = append(songs, songFile{path: entryPath, mod: libEntry.info.ModTime()})
		}
	}
	walk(dir)
	mode := 1
	if GlobalConfig != nil {
		mode = GlobalConfig.App.FolderCoverMode
	}
	sort.Slice(songs, func(i, j int) bool {
		switch mode {
		case 1:
			return songs[i].mod.After(songs[j].mod)
		case 2:
			switch sortMode {
			case 1:
				return songs[i].mod.After(songs[j].mod)
			case 2:
				si := a.playlistContains(songs[i].path)
				sj := a.playlistContains(songs[j].path)
				if si != sj {
					return si
				}
			}
		}
		return songs[i].path < songs[j].path
	})
	for _, s := range songs {
		if img := getCoverFromAudioFile(s.path); img != nil {
			return img
		}
	}
	return nil
}

// coverImageFor returns the cover image of one song or directory. Songs use
// the embedded art, directories prefer the folder cover image when enabled and
// otherwise fall back to the song picked by the folder cover mode. Both end at
// the default cover.
//
// coverImageFor 返回一首歌或目录的封面。歌曲用内嵌封面，目录在启用时优先用
// 文件夹封面图，否则回退到按文件夹封面模式选出的歌曲封面。
// 两者最终回退默认封面。
func (a *App) coverImageFor(songPath string, sortMode int) image.Image {
	if info, err := os.Stat(songPath); err == nil && info.IsDir() {
		if GlobalConfig != nil && GlobalConfig.App.FolderCoverImage {
			if img := folderCoverOf(songPath); img != nil {
				return img
			}
		}
		if img := a.firstEmbeddedCover(songPath, sortMode); img != nil {
			return img
		}
	} else {
		if img := getCoverFromAudioFile(songPath); img != nil {
			return img
		}
		if GlobalConfig != nil && GlobalConfig.App.EnableFolderCovers {
			if img := getFolderCoverImage(songPath); img != nil {
				return img
			}
		}
	}
	if path := getDefaultCoverPath(); path != "" {
		if img, err := loadImageFile(path); err == nil {
			return img
		}
	}
	return nil
}

// coverCardCellWidth returns the width in cells one cover occupies in the
// cover card name display mode.
//
// coverCardCellWidth 返回封面卡片模式下一张封面占用的字符宽度。
func coverCardCellWidth(cellW, cellH int) int {
	pixelCover := cellH * 8 / 3
	return (pixelCover + cellW - 1) / cellW
}

// coverCardFor returns the cached cover render of one song at the card size,
// rendering and caching it on a miss. The cache keeps both the plain and the
// darkened sequence so the dimmed preview and the active column share one
// render.
//
// coverCardFor 返回一首歌卡片尺寸的缓存封面，未命中时渲染并缓存。
// 缓存同时保存普通与暗化序列，使暗化预览与当前列共用一次渲染。
func (a *App) coverCardFor(songPath string, cellW, cellH int, uniform bool, sortMode int) coverCard {
	key := coverCardKey{path: songPath, uniform: uniform}
	a.coverMu.Lock()
	if card, ok := a.coverCards[key]; ok && card.cellW == cellW && card.cellH == cellH {
		a.coverMu.Unlock()
		return card
	}
	a.coverMu.Unlock()

	pixelCover := cellH * 8 / 3
	top := cellH * 2 / 3
	card := coverCard{cellW: cellW, cellH: cellH}
	if img := a.coverImageFor(songPath, sortMode); img != nil {
		b := img.Bounds()
		side := min(b.Dx(), b.Dy())
		square := image.NewRGBA(image.Rect(0, 0, side, side))
		draw.Draw(square, square.Bounds(), img, image.Point{X: b.Min.X + (b.Dx()-side)/2, Y: b.Min.Y + (b.Dy()-side)/2}, draw.Src)
		scaled := resize.Thumbnail(uint(pixelCover), uint(pixelCover), square, resize.Bilinear)
		cropped := image.NewRGBA(image.Rect(0, 0, pixelCover, pixelCover))
		draw.Draw(cropped, cropped.Bounds(), scaled, scaled.Bounds().Min, draw.Src)
		sw := pixelCover
		sh := pixelCover
		canvasW := (sw + cellW - 1) / cellW * cellW
		canvasH := top + sh
		canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
		draw.Draw(canvas, image.Rect(0, top, sw, top+sh), cropped, cropped.Bounds().Min, draw.Over)
		var seq strings.Builder
		if err := renderImageTo(&seq, canvas, 0, 0, uniform); err == nil {
			card.seq = seq.String()
			card.width = canvasW / cellW
			var dimSeq strings.Builder
			dimmed := image.NewRGBA(canvas.Bounds())
			draw.Draw(dimmed, dimmed.Bounds(), canvas, canvas.Bounds().Min, draw.Src)
			darkenImage(dimmed)
			if err := renderImageTo(&dimSeq, dimmed, 0, 0, uniform); err == nil {
				card.dimSeq = dimSeq.String()
			}
		}
	}
	if card.width <= 0 {
		card.width = (pixelCover + cellW - 1) / cellW
	}
	a.coverMu.Lock()
	a.coverCards[key] = card
	a.coverMu.Unlock()
	return card
}

// coverCardTopPad returns the vertical offset that centers the visible cover
// cards in the listing area when its height is not a multiple of the card
// height.
//
// coverCardTopPad 返回可见封面卡片在列表区的垂直偏移，
// 用于列表区高度不是卡片高度整数倍时居中显示。
func coverCardTopPad(listHeight int) int {
	return (listHeight % 3) / 2
}

// coverCardAsync returns the cached cover render immediately and schedules a
// background render plus one collapsed repaint on a miss, so drawing never
// stalls on cover extraction.
//
// coverCardAsync 立即返回缓存封面，未命中时调度后台渲染并合并重绘一次，
// 绘制永不因封面提取而卡顿。
func (a *App) coverCardAsync(songPath string, cellW, cellH int, dim, uniform bool, sortMode int) coverCard {
	key := coverCardKey{path: songPath, uniform: uniform}
	a.coverMu.Lock()
	card, ok := a.coverCards[key]
	if ok && card.cellW == cellW && card.cellH == cellH {
		a.coverMu.Unlock()
		if dim {
			card.seq = card.dimSeq
		}
		return card
	}
	if a.coverPending[key] {
		a.coverMu.Unlock()
		return coverCard{width: coverCardCellWidth(cellW, cellH), cellW: cellW, cellH: cellH}
	}
	a.coverPending[key] = true
	a.coverMu.Unlock()
	go func() {
		a.coverSem <- struct{}{}
		defer func() { <-a.coverSem }()
		a.coverCardFor(songPath, cellW, cellH, uniform, sortMode)
		a.coverMu.Lock()
		delete(a.coverPending, key)
		a.coverMu.Unlock()
		a.requestCoverRedraw()
	}()
	return coverCard{width: coverCardCellWidth(cellW, cellH), cellW: cellW, cellH: cellH}
}

// requestCoverRedraw schedules one repaint after background cover renders.
// Concurrent requests collapse into a single repaint.
//
// requestCoverRedraw 在后台封面渲染后调度一次重绘。并发请求合并为一次重绘。
func (a *App) requestCoverRedraw() {
	if a.coverRedrawPending.Swap(true) {
		return
	}
	go func() {
		time.Sleep(250 * time.Millisecond)
		a.coverRedrawPending.Store(false)
		a.actionQueue <- func() {
			a.pages[a.currentPageIndex].View()
		}
	}()
}

// darkenImage multiplies every pixel with a constant factor so the render
// matches dimmed text in the terminal.
//
// darkenImage 把每个像素乘以固定系数，使渲染效果与终端内的淡化文本一致。
func darkenImage(img *image.RGBA) {
	pix := img.Pix
	for i := 0; i+3 < len(pix); i += 4 {
		pix[i] = pix[i] / 3 * 2
		pix[i+1] = pix[i+1] / 3 * 2
		pix[i+2] = pix[i+2] / 3 * 2
	}
}

// prefetchCoverCards renders the covers of upcoming rows in the background so
// scrolling into them does not stall on cover extraction and encoding.
//
// prefetchCoverCards 在后台渲染后续行的封面，滚到它们时不再因封面提取与
// 编码而卡顿。
func (a *App) prefetchCoverCards(paths []string, cellW, cellH int, uniform bool, sortMode int) {
	key := coverCardKey{uniform: uniform}
	missing := make([]string, 0, len(paths))
	a.coverMu.Lock()
	for _, path := range paths {
		key.path = path
		if _, ok := a.coverCards[key]; !ok && !a.coverPending[key] {
			missing = append(missing, path)
		}
	}
	a.coverMu.Unlock()
	if len(missing) == 0 {
		return
	}
	go func() {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, path := range missing {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				getSongMetadata(path)
				a.coverCardFor(path, cellW, cellH, uniform, sortMode)
			}()
		}
		wg.Wait()
	}()
}
