package main

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"bm/search"

	"github.com/mattn/go-runewidth"
	"github.com/nfnt/resize"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// PlayList displays the list of songs to be played.
//
// PlayList 显示要播放的歌曲列表。
type PlayList struct {
	app    *App
	cursor int // The UI cursor on the viewPlaylist. / UI在viewPlaylist上的光标。
	offset int

	isSearching bool
	searchQuery string
	// searchInputPos is the caret position inside the search input, counted
	// in runes.
	//
	// searchInputPos 是搜索输入框内的光标位置，以字符计。
	searchInputPos  int
	viewPlaylist    []string // The filtered playlist to be displayed. / 要显示的已过滤播放列表。
	originalIndices []int    // Map from viewPlaylist index to app.Playlist index. / 从viewPlaylist索引到app.Playlist索引的映射。

	searchEngine  *search.Engine
	indexSnapshot []string // Playlist content the search index was built from. / 搜索索引构建时所用的播放列表快照。

	// nameDisplayMode is the active song name display mode of the playlist:
	// 0 = default, 1 = hide extension, 2 = align, 3 = title first, 4 = title
	// first with align.
	//
	// nameDisplayMode 是播放列表的歌曲名显示模式：0 = 默认，1 = 隐藏后缀，
	// 2 = 对齐，3 = 歌名在前，4 = 歌名在前且对齐。
	nameDisplayMode int
	// nameDisplayTimer counts down the ticks the name display mode stays
	// visible in the footer.
	//
	// nameDisplayTimer 倒计时歌曲名显示模式在页脚显示的剩余 tick 数。
	nameDisplayTimer int
	// nameWidths caches the name alignment widths of the current view. They are
	// computed once per frame instead of once per row.
	//
	// nameWidths 缓存当前视图的名称对齐宽度。每帧计算一次，不逐行重算。
	nameWidths nameWidths
	// coverCards caches the rendered covers of the cover card name display
	// mode keyed by song path.
	//
	// coverCards 按歌曲路径缓存封面卡片模式的已渲染封面。
	coverCards map[string]coverCard
	// coverMu guards coverCards against the background prefetch workers.
	//
	// coverMu 保护 coverCards 不被后台预取协程并发写入。
	coverMu sync.Mutex

	// Debounce mechanism to prevent accidental rapid removal of the current song.
	// 防抖机制，防止快速连续移除当前播放歌曲。
	lastRemoveTime time.Time
}

// NewPlayList creates a new instance of PlayList.
//
// NewPlayList 创建一个新的 PlayList 实例。
func NewPlayList(app *App) *PlayList {
	return &PlayList{
		app:             app,
		isSearching:     false,
		searchQuery:     "",
		viewPlaylist:    make([]string, 0),
		originalIndices: make([]int, 0),
		searchEngine:    search.New(),
		nameDisplayMode: initialNameDisplayMode(false),
		coverCards:      make(map[string]coverCard),
	}
}

// cycleNameDisplayMode switches to the next song name display mode and
// remembers the choice for the memory mode. The sync option keeps the Library
// on the same mode.
//
// cycleNameDisplayMode 切换到下一个歌曲名显示模式，并为记忆模式保存该选择。
// 同步选项开启时媒体库跟随同一模式。
func (p *PlayList) cycleNameDisplayMode() {
	p.app.applyNameDisplayMode(false, nextNameDisplayMode(p.nameDisplayMode))
	p.nameDisplayTimer = nameDisplayTicks
}

// trackNames returns the base names of the visible playlist.
//
// trackNames 返回可见播放列表的基础名列表。
func (p *PlayList) trackNames() []string {
	names := make([]string, 0, len(p.viewPlaylist))
	for _, trackPath := range p.viewPlaylist {
		names = append(names, filepath.Base(trackPath))
	}
	return names
}

// Init prepares the initial view for the playlist.
//
// Init 准备播放列表的初始视图。
func (p *PlayList) Init() {
	p.filterPlaylist()
}

// filterPlaylist updates the viewPlaylist based on the searchQuery.
//
// filterPlaylist 根据 searchQuery 更新 viewPlaylist。
func (p *PlayList) filterPlaylist() {
	p.viewPlaylist = make([]string, 0)
	p.originalIndices = make([]int, 0)

	if p.searchQuery == "" {
		p.viewPlaylist = p.app.Playlist
		for i := range p.app.Playlist {
			p.originalIndices = append(p.originalIndices, i)
		}
	} else {
		type scoredSong struct {
			path  string
			score float64
			index int
		}
		var scoredSongs []scoredSong

		p.ensureSearchIndex()

		query := p.searchEngine.Prepare(p.searchQuery)
		for i, songPath := range p.app.Playlist {
			songName := filepath.Base(songPath)
			score := p.searchEngine.ScorePrepared(query, songName)
			if score > 0 {
				scoredSongs = append(scoredSongs, scoredSong{
					path:  songPath,
					score: score,
					index: i,
				})
			}
		}

		sort.Slice(scoredSongs, func(i, j int) bool {
			if math.Abs(scoredSongs[i].score-scoredSongs[j].score) > 0.0001 {
				return scoredSongs[i].score > scoredSongs[j].score
			}
			return scoredSongs[i].index < scoredSongs[j].index
		})

		for _, scored := range scoredSongs {
			p.viewPlaylist = append(p.viewPlaylist, scored.path)
			p.originalIndices = append(p.originalIndices, scored.index)
		}
	}

	p.clampCursor()
}

// clampCursor keeps the cursor within the bounds of the current playlist view.
//
// clampCursor 将光标保持在当前播放列表视图的范围内。
func (p *PlayList) clampCursor() {
	if p.cursor >= len(p.viewPlaylist) {
		p.cursor = max(len(p.viewPlaylist)-1, 0)
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
}

// mapCursorToFullList maps the cursor position from the filtered view back to the
// corresponding index of the full playlist, so clearing the search keeps the
// pointer where the user was.
//
// mapCursorToFullList 将过滤视图中的光标位置映射回完整播放列表的对应索引，
// 使清除搜索后指针仍停留在用户原先的位置。
func (p *PlayList) mapCursorToFullList() {
	if p.cursor >= 0 && p.cursor < len(p.originalIndices) {
		p.cursor = p.originalIndices[p.cursor]
	}
}

// ensureSearchIndex rebuilds the search index only when the playlist changed
// since the last build, so typing in search does not rebuild it every keystroke.
//
// ensureSearchIndex 仅在播放列表自上次构建后发生变化时重建搜索索引，
// 避免搜索时每敲一个键都重建整个索引。
func (p *PlayList) ensureSearchIndex() {
	if slices.Equal(p.indexSnapshot, p.app.Playlist) {
		return
	}
	p.indexSnapshot = slices.Clone(p.app.Playlist)
	p.searchEngine.BuildFromPaths(p.app.Playlist)
}

// HandleKey handles user input for the playlist.
//
// HandleKey 处理播放列表的用户输入。
func (p *PlayList) HandleKey(key rune) (Page, bool, error) {
	if p.isSearching {
		runes := []rune(p.searchQuery)
		if p.searchInputPos > len(runes) {
			p.searchInputPos = len(runes)
		}
		if IsKey(key, GlobalConfig.Keymap.Playlist.SearchMode.ConfirmSearch) {
			p.isSearching = false
		} else if IsKey(key, GlobalConfig.Keymap.Playlist.SearchMode.EscapeSearch) {
			p.isSearching = false
			p.mapCursorToFullList()
			p.searchQuery = ""
			p.searchInputPos = 0
			p.filterPlaylist()
		} else if IsKey(key, GlobalConfig.Keymap.Playlist.SearchMode.SearchBackspace) {
			if p.searchInputPos > 0 {
				p.searchQuery = string(runes[:p.searchInputPos-1]) + string(runes[p.searchInputPos:])
				p.searchInputPos--
				p.cursor = 0
				p.offset = 0
				p.filterPlaylist()
			}
		} else if key == KeyDelete {
			if p.searchInputPos < len(runes) {
				p.searchQuery = string(runes[:p.searchInputPos]) + string(runes[p.searchInputPos+1:])
				p.cursor = 0
				p.offset = 0
				p.filterPlaylist()
			}
		} else if key == KeyArrowLeft {
			if p.searchInputPos > 0 {
				p.searchInputPos--
			}
		} else if key == KeyArrowRight {
			if p.searchInputPos < len(runes) {
				p.searchInputPos++
			}
		} else if key == KeyHome {
			p.searchInputPos = 0
		} else if key == KeyEnd {
			p.searchInputPos = len(runes)
		} else if key == KeyArrowUp || key == KeyArrowDown {
			p.isSearching = false
		} else if key >= 32 {
			p.searchQuery = string(runes[:p.searchInputPos]) + string(key) + string(runes[p.searchInputPos:])
			p.searchInputPos++
			p.cursor = 0
			p.offset = 0
			p.filterPlaylist()
		}
		p.View()
		return nil, false, nil
	}

	needRedraw := true
	if IsKey(key, GlobalConfig.Keymap.Playlist.NameDisplay) {
		p.cycleNameDisplayMode()
	} else if IsKey(key, GlobalConfig.Keymap.Playlist.SearchMode.EscapeSearch) {
		if p.searchQuery != "" {
			p.mapCursorToFullList()
			p.searchQuery = ""
			p.filterPlaylist()
		}
	} else if IsKey(key, GlobalConfig.Keymap.Playlist.Search) {
		p.isSearching = true
		p.searchInputPos = len([]rune(p.searchQuery))
	} else if IsKey(key, GlobalConfig.Keymap.Playlist.PlaySong) {
		if len(p.viewPlaylist) > 0 && p.cursor >= 0 && p.cursor < len(p.viewPlaylist) {
			songPath := p.viewPlaylist[p.cursor]
			if err := p.app.PlaySong(songPath); err != nil {
				// Handle error
			}
		}
		needRedraw = false
	} else if IsKey(key, GlobalConfig.Keymap.Playlist.NavUp) {
		if len(p.viewPlaylist) > 0 {
			oldCursor := p.cursor
			p.cursor = (p.cursor - 1 + len(p.viewPlaylist)) % len(p.viewPlaylist)
			if p.tryFastCursorMove(oldCursor) {
				needRedraw = false
			}
		}
	} else if IsKey(key, GlobalConfig.Keymap.Playlist.NavDown) {
		if len(p.viewPlaylist) > 0 {
			oldCursor := p.cursor
			p.cursor = (p.cursor + 1) % len(p.viewPlaylist)
			if p.tryFastCursorMove(oldCursor) {
				needRedraw = false
			}
		}
	} else if IsKey(key, GlobalConfig.Keymap.Playlist.RemoveSong) {
		oldCursor := p.cursor
		p.removeCurrentSong()
		if oldCursor < len(p.viewPlaylist) {
			p.cursor = oldCursor
		} else if len(p.viewPlaylist) > 0 {
			p.cursor = len(p.viewPlaylist) - 1
		}
	} else {
		needRedraw = false
	}

	if needRedraw {
		p.View()
	}
	return nil, false, nil
}

// escapeBack performs one outward step: leave the search input or clear the
// search results. It reports whether anything was still left to back out of.
//
// escapeBack 执行一步向外操作：退出搜索输入或清除搜索结果。
// 返回值表示是否还有可后退的空间。
func (p *PlayList) escapeBack() bool {
	if p.isSearching {
		p.isSearching = false
		p.mapCursorToFullList()
		p.searchQuery = ""
		p.filterPlaylist()
		return true
	}
	if p.searchQuery != "" {
		p.mapCursorToFullList()
		p.searchQuery = ""
		p.filterPlaylist()
		return true
	}
	return false
}

// removeCurrentSong removes the song at the current cursor position.
//
// removeCurrentSong 删除当前光标位置的歌曲。
func (p *PlayList) removeCurrentSong() {
	if p.cursor < 0 || p.cursor >= len(p.viewPlaylist) {
		return
	}

	originalIndex := p.originalIndices[p.cursor]
	songPath := p.app.Playlist[originalIndex]
	wasPlayingSong := (p.app.playingSongPath() == songPath)

	if wasPlayingSong {
		currentTime := time.Now()
		debounceMs := GlobalConfig.App.SwitchDebounceMs
		if debounceMs == 0 {
			debounceMs = 200
		}
		if currentTime.Sub(p.lastRemoveTime) < time.Duration(debounceMs)*time.Millisecond {
			return
		}
		p.lastRemoveTime = currentTime
	}

	p.app.setPlaylist(append(p.app.Playlist[:originalIndex], p.app.Playlist[originalIndex+1:]...))
	if err := SavePlaylist(p.app.Playlist, p.app.LibraryPath); err != nil {
		l.Warnf("failed to save playlist: %v\n\n警告: 保存播放列表失败: %v", err, err)
	}

	p.app.removeFromPlayHistory(songPath)

	for _, page := range p.app.pages {
		if libPage, ok := page.(*Library); ok {
			delete(libPage.selected, songPath)
			libPage.dirSelectionCache = make(map[string]bool)
			if libPage.searchQuery != "" {
				libPage.filterSongs()
			}
			break
		}
	}

	p.filterPlaylist()

	if len(p.app.Playlist) == 0 {
		p.stopPlaybackAndShowEmptyState()
	} else if wasPlayingSong {
		nextIndex := originalIndex
		if nextIndex >= len(p.app.Playlist) {
			nextIndex = len(p.app.Playlist) - 1
		}
		p.app.PlaySongWithSwitchAndRender(p.app.Playlist[nextIndex], false, false)
	}
}

// stopPlaybackAndShowEmptyState stops playback and shows an empty state for the player page.
//
// stopPlaybackAndShowEmptyState 停止播放并显示播放器页面的空状态。
func (p *PlayList) stopPlaybackAndShowEmptyState() {
	p.app.stopPlaybackAndClear()
}

// HandleSignal redraws the view on resize.
//
// HandleSignal 在调整大小时重绘视图。
func (p *PlayList) HandleSignal(sig os.Signal) error {
	if sig == syscall.SIGWINCH {
		p.View()
	}
	return nil
}

// View renders the playlist.
//
// View 渲染播放列表。
func (p *PlayList) View() {
	p.filterPlaylist()
	p.nameWidths = nameDisplayWidths(p.nameDisplayMode, p.trackNames())
	p.app.beginFrame()
	defer p.app.endFrame()
	var buf strings.Builder
	defer func() { fmt.Print(buf.String()) }()
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		w, h = 80, 24
	}

	if !p.app.diffRender {
		buf.WriteString("\x1b[2J\x1b[3J\x1b[H")
	}

	title := "PlayList"
	titleX := (w - len(title)) / 2
	fmt.Fprintf(&buf, "\x1b[1;1H\x1b[K\x1b[1;%dH\x1b[1m%s\x1b[0m", titleX, title)
	buf.WriteString("\x1b[2;1H\x1b[K")

	listHeight := h - 4
	rowsPerItem := 1
	if p.nameDisplayMode == nameDisplayCoverCard {
		rowsPerItem = 3
	}
	visibleItems := listHeight / rowsPerItem

	var footer string
	if p.isSearching || p.searchQuery != "" {
		footer = fmt.Sprintf("Search: %s", p.searchQuery)
	} else {
		footer = ""
	}
	if p.nameDisplayTimer > 0 {
		footer = "Name: " + nameDisplayModeName(p.nameDisplayMode)
	}
	if len(footer) > w {
		footer = "..." + footer[len(footer)-w+3:]
	}
	footerX := max((w-len(footer))/2, 1)
	fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[K", h)
	fmt.Fprintf(&buf, "\x1b[%d;%dH\x1b[37m%s\x1b[0m", h, footerX, footer)
	if p.isSearching {
		runes := []rune(p.searchQuery)
		pos := min(p.searchInputPos, len(runes))
		cursorX := footerX + runewidth.StringWidth("Search: "+string(runes[:pos]))
		if cursorX <= w {
			fmt.Fprintf(&buf, "\x1b[%d;%dH█", h, cursorX)
		}
	}

	if len(p.viewPlaylist) == 0 {
		for i := range listHeight {
			fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[K", i+3)
		}
		msg := "PlayList is empty"
		if p.searchQuery != "" {
			msg = "No songs match your search"
		}
		msg2 := "Add songs from the Library tab"
		msgX := (w - len(msg)) / 2
		msg2X := (w - len(msg2)) / 2
		centerRow := h / 2

		fmt.Fprintf(&buf, "\x1b[%d;%dH\x1b[90m%s\x1b[0m", centerRow-1, msgX, msg)
		if p.searchQuery == "" {
			fmt.Fprintf(&buf, "\x1b[%d;%dH\x1b[90m%s\x1b[0m", centerRow+1, msg2X, msg2)
		}
		return
	}

	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+visibleItems {
		p.offset = p.cursor - visibleItems + 1
	}

	if p.nameDisplayMode == nameDisplayCoverCard {
		cellW, cellH := terminalCellSize()
		topPad := coverCardTopPad(listHeight)
		for i := range visibleItems {
			p.drawCoverCard(&buf, w, i, p.offset+i, cellW, cellH, topPad)
		}
		paths := make([]string, 0, visibleItems*2)
		paths = append(paths, p.coverPathsInRange(p.offset-visibleItems, p.offset)...)
		paths = append(paths, p.coverPathsInRange(p.offset+visibleItems, p.offset+visibleItems*2)...)
		p.prefetchCoverCards(paths, cellW, cellH)
	} else {
		for i := range listHeight {
			p.drawTrackListRow(&buf, w, i, p.offset+i)
		}
	}

	fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[K", h-1)

	totalItems := len(p.viewPlaylist)
	thumbSize := 0
	thumbStart := 0
	if totalItems > visibleItems {
		thumbSize = max(listHeight*visibleItems/totalItems, 1)
		scrollRange := totalItems - visibleItems
		thumbRange := listHeight - thumbSize
		if scrollRange > 0 {
			thumbStart = p.offset * thumbRange / scrollRange
		}
	}
	for i := range listHeight {
		cell := "│"
		if totalItems <= visibleItems {
			cell = " "
		} else if i >= thumbStart && i < thumbStart+thumbSize {
			cell = "┃"
		}
		fmt.Fprintf(&buf, "\x1b[%d;%dH%s", i+3, w, cell)
	}
}

// coverCard is one cached cover render for the cover card name display mode:
// the image sequence, its width in cells and the cell size it was rendered
// for.
//
// coverCard 是封面卡片模式的一张缓存封面：图像序列、字符宽度与渲染时的
// 单元格尺寸。
type coverCard struct {
	seq          string
	width        int
	cellW, cellH int
}

// coverImageFor returns the cover image of one song: the embedded art, a
// folder cover when enabled, or the default cover.
//
// coverImageFor 返回一首歌的封面：内嵌封面、启用时的文件夹封面或默认封面。
func coverImageFor(songPath string) image.Image {
	if img := getCoverFromAudioFile(songPath); img != nil {
		return img
	}
	if GlobalConfig != nil && GlobalConfig.App.EnableFolderCovers {
		if img := getFolderCoverImage(songPath); img != nil {
			return img
		}
	}
	if path := getDefaultCoverPath(); path != "" {
		if img, err := loadImageFile(path); err == nil {
			return img
		}
	}
	return nil
}

// terminalCellSize returns the pixel size of one terminal cell from the
// window size, falling back to a conservative guess when the terminal does
// not report pixel dimensions.
//
// terminalCellSize 从窗口尺寸返回一个终端单元格的像素尺寸，终端不报告
// 像素尺寸时用保守估计。
func terminalCellSize() (int, int) {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Xpixel == 0 || ws.Ypixel == 0 {
		return 10, 20
	}
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w == 0 || h == 0 {
		return 10, 20
	}
	cellW := int(ws.Xpixel) / w
	cellH := int(ws.Ypixel) / h
	if cellW <= 0 {
		cellW = 10
	}
	if cellH <= 0 {
		cellH = 20
	}
	return cellW, cellH
}

// coverCardFor returns the cached cover render of one song at two rows tall,
// rendering and caching it on a miss.
//
// coverCardFor 返回一首歌两行高的缓存封面，未命中时渲染并缓存。
func (p *PlayList) coverCardFor(songPath string, cellW, cellH int) coverCard {
	p.coverMu.Lock()
	if card, ok := p.coverCards[songPath]; ok && card.cellW == cellW && card.cellH == cellH {
		p.coverMu.Unlock()
		return card
	}
	p.coverMu.Unlock()
	pixelCover := cellH * 8 / 3
	card := coverCard{cellW: cellW, cellH: cellH}
	if img := coverImageFor(songPath); img != nil {
		b := img.Bounds()
		side := min(b.Dx(), b.Dy())
		square := image.NewRGBA(image.Rect(0, 0, side, side))
		draw.Draw(square, square.Bounds(), img, image.Point{X: b.Min.X + (b.Dx()-side)/2, Y: b.Min.Y + (b.Dy()-side)/2}, draw.Src)
		scaled := resize.Thumbnail(uint(pixelCover), uint(pixelCover), square, resize.Bilinear)
		cropped := image.NewRGBA(image.Rect(0, 0, pixelCover, pixelCover))
		draw.Draw(cropped, cropped.Bounds(), scaled, scaled.Bounds().Min, draw.Src)
		top := cellH * 2 / 3
		sw := pixelCover
		sh := pixelCover
		canvasW := (sw + cellW - 1) / cellW * cellW
		canvasH := top + sh
		canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
		draw.Draw(canvas, image.Rect(0, top, sw, top+sh), cropped, cropped.Bounds().Min, draw.Over)
		var seq strings.Builder
		if err := renderImageTo(&seq, canvas, 0, 0); err == nil {
			card.seq = seq.String()
			card.width = canvasW / cellW
		}
	}
	if card.width <= 0 {
		card.width = (pixelCover + cellW - 1) / cellW
	}
	p.coverMu.Lock()
	p.coverCards[songPath] = card
	p.coverMu.Unlock()
	return card
}

// coverPathsInRange returns the song paths of the playlist rows in the range.
//
// coverPathsInRange 返回范围内播放列表行的歌曲路径。
func (p *PlayList) coverPathsInRange(from, to int) []string {
	if from < 0 {
		from = 0
	}
	if to > len(p.viewPlaylist) {
		to = len(p.viewPlaylist)
	}
	return p.viewPlaylist[from:to]
}

// prefetchCoverCards renders the covers of upcoming rows in the background so
// scrolling into them does not stall on cover extraction and encoding.
//
// prefetchCoverCards 在后台渲染后续行的封面，滚到它们时不再因封面提取与
// 编码而卡顿。
func (p *PlayList) prefetchCoverCards(paths []string, cellW, cellH int) {
	missing := make([]string, 0, len(paths))
	p.coverMu.Lock()
	for _, path := range paths {
		if _, ok := p.coverCards[path]; !ok {
			missing = append(missing, path)
		}
	}
	p.coverMu.Unlock()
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
				p.coverCardFor(path, cellW, cellH)
			}()
		}
		wg.Wait()
	}()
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

// drawCoverCard renders one song as a three-row card: the cover sits left,
// two thirds of a row taller than the two text rows so consecutive covers
// keep a small gap, with the title over the artist and album on the right.
// The cursor highlight spans both text rows at the width of the longer one
// plus a small pad, matching the library rows.
//
// drawCoverCard 把一首歌绘制为三行卡片：封面居左，比两行文本高出三分之二行，
// 上下封面之间保留小间隙，右侧为歌名与歌手专辑两行。光标高亮覆盖两行文本，
// 宽度取较长一行加少量填充，与媒体库行一致。
func (p *PlayList) drawCoverCard(buf *strings.Builder, w, itemRow, trackIndex, cellW, cellH, topPad int) {
	y := itemRow*3 + 3 + topPad
	canvasY := y - 1
	if trackIndex < 0 || trackIndex >= len(p.viewPlaylist) {
		for row := range 3 {
			fmt.Fprintf(buf, "\x1b[%d;1H\x1b[K", y+row)
		}
		return
	}
	trackPath := p.viewPlaylist[trackIndex]
	title, artist, album := getSongMetadata(trackPath)
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(trackPath), filepath.Ext(trackPath))
	}
	sub := artist
	if album != "" {
		if sub != "" {
			sub += " - "
		}
		sub += album
	}
	card := p.coverCardFor(trackPath, cellW, cellH)
	textX := card.width + 2
	textW := max(w-1-textX, 0)

	style := "\x1b[32m"
	if trackPath == p.app.currentSongPath {
		style = "\x1b[31m"
	}
	if p.app.IsFileCorrupted(trackPath) {
		style = "\x1b[33m"
	}
	if trackIndex == p.cursor {
		style += "\x1b[7m"
	}
	prefix := ""
	if p.app.IsFileCorrupted(trackPath) {
		prefix = "⚠ "
	}
	for row := range 4 {
		fmt.Fprintf(buf, "\x1b[%d;%dH\x1b[K", canvasY+row, card.width+1)
	}
	line1 := truncateWithEllipsis(prefix+title, textW)
	line2 := truncateWithEllipsis(sub, textW)
	if trackIndex == p.cursor {
		hlW := max(runewidth.StringWidth(line1), runewidth.StringWidth(line2)) + cursorRowPad
		line1 += strings.Repeat(" ", max(hlW-runewidth.StringWidth(line1), 0))
		line2 += strings.Repeat(" ", max(hlW-runewidth.StringWidth(line2), 0))
	}
	fmt.Fprintf(buf, "\x1b[%d;%dH%s%s\x1b[0m", y, textX, style, line1)
	fmt.Fprintf(buf, "\x1b[%d;%dH%s%s\x1b[0m", y+1, textX, style, line2)
	if card.seq != "" {
		fmt.Fprintf(buf, "\x1b[%d;1H%s", canvasY, card.seq)
	}
}

// drawTrackListRow renders one playlist row into buf.
//
// drawTrackListRow 向 buf 渲染一行播放列表内容。
func (p *PlayList) drawTrackListRow(buf *strings.Builder, w, screenRow, trackIndex int) {
	y := screenRow + 3
	if trackIndex < 0 || trackIndex >= len(p.viewPlaylist) {
		fmt.Fprintf(buf, "\x1b[%d;1H\x1b[K", y)
		return
	}

	trackPath := p.viewPlaylist[trackIndex]
	row := rowText{}
	row.first, row.second, row.aligned = nameDisplayRow(filepath.Base(trackPath), p.nameDisplayMode)

	style := "\x1b[32m"
	if trackPath == p.app.currentSongPath {
		style = "\x1b[31m"
	}
	if p.app.IsFileCorrupted(trackPath) {
		style = "\x1b[33m"
	}
	if trackIndex == p.cursor {
		style += "\x1b[7m"
	}

	row.prefix = "✓ "
	if p.app.IsFileCorrupted(trackPath) {
		row.prefix = "⚠ "
	}
	buf.WriteString(drawColumnCell(1, w-2, y, row, style, trackIndex == p.cursor, false, p.nameWidths))
}

// tryFastCursorMove redraws only the old and new cursor rows after a cursor move
// that keeps the view window in place. It reports whether the redraw already
// happened and only runs in differential rendering mode.
//
// tryFastCursorMove 在光标移动不改变视图窗口时只重绘新旧光标行。
// 返回值表示是否已完成重绘，仅在差分渲染模式下生效。
func (p *PlayList) tryFastCursorMove(oldCursor int) bool {
	if !p.app.diffRender {
		return false
	}
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		w, h = 80, 24
	}
	listHeight := h - 4

	newOffset := min(p.cursor, p.offset)
	if p.cursor >= newOffset+listHeight {
		newOffset = p.cursor - listHeight + 1
	}
	if newOffset != p.offset {
		return false
	}

	var buf strings.Builder
	if p.nameDisplayMode == nameDisplayCoverCard {
		cellW, cellH := terminalCellSize()
		topPad := coverCardTopPad(listHeight)
		p.drawCoverCard(&buf, w, oldCursor-p.offset, oldCursor, cellW, cellH, topPad)
		p.drawCoverCard(&buf, w, p.cursor-p.offset, p.cursor, cellW, cellH, topPad)
		visibleItems := listHeight / 3
		paths := make([]string, 0, visibleItems*2)
		paths = append(paths, p.coverPathsInRange(p.offset-visibleItems, p.offset)...)
		paths = append(paths, p.coverPathsInRange(p.offset+visibleItems, p.offset+visibleItems*2)...)
		p.prefetchCoverCards(paths, cellW, cellH)
	} else {
		p.drawTrackListRow(&buf, w, oldCursor-p.offset, oldCursor)
		p.drawTrackListRow(&buf, w, p.cursor-p.offset, p.cursor)
	}
	fmt.Print(buf.String())
	return true
}

// Tick for PlayList does nothing, as it's event-driven.
//
// PlayList的Tick方法不执行任何操作，因为它是事件驱动的。
// Tick counts down the name display footer and restores the normal footer
// when the countdown ends.
//
// Tick 递减歌曲名显示页脚的倒计时，倒计时结束时恢复普通页脚。
func (p *PlayList) Tick() {
	if p.nameDisplayTimer > 0 {
		p.nameDisplayTimer--
		if p.nameDisplayTimer == 0 {
			p.View()
		}
	}
}
