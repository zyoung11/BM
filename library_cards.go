package main

import (
	"fmt"
	"path/filepath"
	"strings"

)

// coverCards reports whether the browsing lists draw three-row cover cards.
// Search views always fall back to the whole-line rows.
//
// coverCards 报告浏览列表是否绘制三行高的封面卡片。搜索视图始终回退到整行。
func (p *Library) coverCards() bool {
	return p.nameDisplayMode == nameDisplayCoverCard && !p.isSearching && p.searchQuery == ""
}

// coverCardText returns the two display lines of one entry in the cover card
// mode: the directory name or the song title above the artist and the album.
// Metadata is read asynchronously so drawing never stalls on audio files.
//
// coverCardText 返回封面卡片模式下一个条目的两行显示文本：目录名或歌名在上，
// 歌手与专辑在下。元数据异步读取，绘制不阻塞。
func (a *App) coverCardText(fullPath string, isDir bool) (string, string) {
	if isDir {
		return filepath.Base(fullPath) + "/", ""
	}
	title, artist, album := a.songMetadataAsync(fullPath)
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath))
	}
	if _, fileTitle, _, ok := songNameParts(filepath.Base(fullPath)); ok && displayWidth(fileTitle) > displayWidth(title) {
		title = fileTitle
	}
	sub := artist
	if album != "" {
		if sub != "" {
			sub += " - "
		}
		sub += album
	}
	return title, sub
}

// coverCardColumnWidth measures the display width one column needs for its
// cover card rows from the actual display lines. Metadata is read
// asynchronously so measuring never stalls and the width refines as the
// background reads land.
//
// coverCardColumnWidth 按实际显示文本测量一列封面卡片行所需的宽度。
// 元数据异步读取，测量不阻塞，宽度随后台读取完成而精确。
func (p *Library) coverCardColumnWidth(col libraryColumn, cellW, cellH int) int {
	coverW := coverCardCellWidth(cellW, cellH)
	width := 1
	for _, libEntry := range col.entries {
		fullPath := filepath.Join(col.path, libEntry.entry.Name())
		line1, line2 := p.app.coverCardText(fullPath, libEntry.isDir)
		width = max(width, coverW+4+max(displayWidth(line1), displayWidth(line2)))
	}
	return width
}

// entryPathsInRange returns the entry paths of one column row range.
//
// entryPathsInRange 返回一列行范围内的条目路径。
func entryPathsInRange(col libraryColumn, from, to int) []string {
	if from < 0 {
		from = 0
	}
	if from > len(col.entries) {
		from = len(col.entries)
	}
	if to > len(col.entries) {
		to = len(col.entries)
	}
	if to < from {
		to = from
	}
	paths := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		paths = append(paths, filepath.Join(col.path, col.entries[i].entry.Name()))
	}
	return paths
}

// drawCoverCardEntry draws one library entry as a three-row cover card inside
// the given column: the cover sits left and spans two thirds of a row beyond
// the two text rows so consecutive covers keep a small gap. The dim variant
// darkens cover and text for the ancestor and preview columns.
//
// drawCoverCardEntry 把一个媒体库条目绘制为列内三行封面卡片：封面居左并比
// 两行文本高出三分之二行，上下封面之间保留小间隙。暗化版本为祖先列与
// 预览列调暗封面与文本。
func (p *Library) drawCoverCardEntry(buf *strings.Builder, geom columnGeometry, itemRow, topPad, entryIdx int, dim bool, cellW, cellH int) {
	col := geom.col
	y := 3 + itemRow*3 + topPad
	canvasY := y - 1
	if entryIdx < 0 || entryIdx >= len(col.entries) {
		for row := range 3 {
			fmt.Fprintf(buf, "\x1b[%d;%dH%s", y+row, geom.x, strings.Repeat(" ", geom.width))
		}
		return
	}
	libEntry := col.entries[entryIdx]
	fullPath := filepath.Join(col.path, libEntry.entry.Name())
	line1, line2 := p.app.coverCardText(fullPath, libEntry.isDir)

	style := "\x1b[0m"
	prefix := ""
	if libEntry.isDir {
		isSelected := false
		if cached, ok := p.dirSelectionCache[fullPath]; ok {
			isSelected = cached
		} else {
			isSelected = p.dirHasSelection(fullPath)
			p.dirSelectionCache[fullPath] = isSelected
		}
		if isSelected {
			prefix = "✓ "
			style += "\x1b[32m"
		} else {
			prefix = "▸ "
		}
	} else if p.selected[fullPath] {
		prefix = "✓ "
		style += "\x1b[32m"
	}
	if fullPath == p.app.currentSongPath {
		style += "\x1b[31m"
	}
	if entryIdx == col.cursor {
		if dim {
			style += dimCursorFg + "\x1b[7m"
		} else {
			style += "\x1b[7m"
		}
	} else if dim {
		style += "\x1b[2m"
	}

	coverW := coverCardCellWidth(cellW, cellH)
	textX := geom.x + coverW + 1
	textW := max(geom.width-coverW-2, 0)
	l1 := truncateWithEllipsis(" "+prefix+line1, textW)
	l2 := truncateWithEllipsis(" "+strings.Repeat(" ", displayWidth(prefix))+line2, textW)
	if entryIdx == col.cursor {
		hlW := min(max(displayWidth(l1), displayWidth(l2))+cursorRowPad, textW)
		l1 += strings.Repeat(" ", max(hlW-displayWidth(l1), 0))
		l2 += strings.Repeat(" ", max(hlW-displayWidth(l2), 0))
	}
	fill := strings.Repeat(" ", max(geom.width-coverW-1, 0))
	for row := range 4 {
		fmt.Fprintf(buf, "\x1b[%d;%dH%s", canvasY+row, geom.x+coverW+1, fill)
	}
	card := p.app.coverCardAsync(fullPath, cellW, cellH, dim, true, p.sortMode)
	if card.seq != "" {
		fmt.Fprintf(buf, "\x1b[%d;%dH%s", canvasY, geom.x, card.seq)
	}
	fmt.Fprintf(buf, "\x1b[%d;%dH%s%s\x1b[0m", y, textX, style, l1)
	fmt.Fprintf(buf, "\x1b[%d;%dH%s%s\x1b[0m", y+1, textX, style, l2)
}

// redrawCoverCardPreview repaints the preview strip of the cover card mode
// after a cursor move, leaving the navigation columns untouched. It also
// repaints the scrollbar because the erase pass covers its column.
//
// redrawCoverCardPreview 在光标移动后仅重绘封面卡片模式的预览区，
// 不碰导航列。擦除会经过滚动条列，因此一并重画滚动条。
func (p *Library) redrawCoverCardPreview(w, listHeight int) string {
	geoms, preview := p.planColumns(w, listHeight)
	if len(geoms) == 0 {
		return ""
	}
	lastGeom := geoms[len(geoms)-1]
	previewX := p.previewAnchorX(lastGeom)
	visibleItems := listHeight / 3
	topPad := coverCardTopPad(listHeight)
	cellW, cellH := terminalCellSize()

	var buf strings.Builder
	for row := range listHeight {
		fmt.Fprintf(&buf, "\x1b[%d;%dH\x1b[K", row+3, previewX)
	}
	if preview != nil {
		for item := range visibleItems {
			p.drawCoverCardEntry(&buf, *preview, item, topPad, preview.col.offset+item, true, cellW, cellH)
		}
	}
	buf.WriteString(p.drawScrollbar(listHeight, visibleItems, len(p.entries), p.offset))
	return buf.String()
}

// renderCoverCardColumns draws the multi-column browser with three-row cover
// cards: the ancestor columns dimmed, the current column active and the
// preview dimmed to its right.
//
// renderCoverCardColumns 用三行封面卡片绘制多列浏览器：祖先列暗化，
// 当前列正常，预览列在其右侧暗化。
func (p *Library) renderCoverCardColumns(w, listHeight int) string {
	geoms, preview := p.planColumns(w, listHeight)
	if len(geoms) == 0 {
		return ""
	}
	last := len(geoms) - 1
	visibleItems := listHeight / 3
	for i := range geoms {
		if i != last {
			col := &geoms[i].col
			if col.cursor >= 0 {
				if col.cursor < col.offset {
					col.offset = col.cursor
				}
				if col.cursor >= col.offset+visibleItems {
					col.offset = col.cursor - visibleItems + 1
				}
			}
			col.offset = max(0, min(col.offset, max(len(col.entries)-visibleItems, 0)))
		}
	}
	topPad := coverCardTopPad(listHeight)
	cellW, cellH := terminalCellSize()

	var buf strings.Builder
	for row := range listHeight {
		fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[K", row+3)
	}
	for i, geom := range geoms {
		dim := i != last
		for item := range visibleItems {
			p.drawCoverCardEntry(&buf, geom, item, topPad, geom.col.offset+item, dim, cellW, cellH)
		}
	}
	if preview != nil {
		for item := range visibleItems {
			p.drawCoverCardEntry(&buf, *preview, item, topPad, preview.col.offset+item, true, cellW, cellH)
		}
	}
	cur := geoms[last].col
	paths := entryPathsInRange(cur, cur.offset-visibleItems, cur.offset)
	paths = append(paths, entryPathsInRange(cur, cur.offset+visibleItems, cur.offset+visibleItems*2)...)
	p.app.prefetchCoverCards(paths, cellW, cellH, true, p.sortMode)
	return buf.String()
}
