package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// coverCards reports whether the browsing and search lists draw three-row
// cover cards.
//
// coverCards 报告浏览与搜索列表是否绘制三行高的封面卡片。
func (p *Library) coverCards() bool {
	return p.nameDisplayMode == nameDisplayCoverCard
}

// columnItemCount returns the number of entries one column lists: search
// results or browsing entries.
//
// columnItemCount 返回一列列出的条目数：搜索结果或目录条目。
func columnItemCount(col libraryColumn) int {
	if col.isSearch {
		return len(col.items)
	}
	return len(col.entries)
}

// columnItemPath returns the full path of one column entry: a search result
// path, or a browsing entry joined with the column directory.
//
// columnItemPath 返回一列单个条目的完整路径：搜索结果路径，
// 或目录条目与列目录的拼接。
func columnItemPath(col libraryColumn, idx int) string {
	if col.isSearch {
		if idx < 0 || idx >= len(col.items) {
			return ""
		}
		return col.items[idx]
	}
	if idx < 0 || idx >= len(col.entries) {
		return ""
	}
	return filepath.Join(col.path, col.entries[idx].entry.Name())
}

// columnItemIsDir reports whether one column entry is a directory.
//
// columnItemIsDir 判断一列的单个条目是否为目录。
func (p *Library) columnItemIsDir(col libraryColumn, idx int) bool {
	if col.isSearch {
		if idx < 0 || idx >= len(col.items) {
			return false
		}
		return p.globalDirSet[col.items[idx]]
	}
	if idx < 0 || idx >= len(col.entries) {
		return false
	}
	return col.entries[idx].isDir
}

// coverCardText returns the two display lines of one entry in the cover card
// mode: the directory name or the song title above the artist and the album.
// Metadata is read asynchronously so drawing never stalls on audio files. The
// third result reports whether the tags are still on their way, which is the
// signal a cached column width waits for.
//
// coverCardText 返回封面卡片模式下一个条目的两行显示文本：目录名或歌名在上，
// 歌手与专辑在下。元数据异步读取，绘制不阻塞。第三个返回值报告标签是否
// 仍在读取中，它是缓存列宽等待的信号。
func (a *App) coverCardText(fullPath string, isDir bool) (string, string, bool) {
	if isDir {
		return filepath.Base(fullPath) + "/", "", false
	}
	title, artist, album, pending := a.songMetadataAsync(fullPath)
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
	return title, sub, pending
}

// columnWidthKey identifies one measured cover card column by its directory,
// the search query a result column was measured under and the cell size the
// width was measured for. A result column has no directory path, so its query
// is what tells two result sets apart.
//
// columnWidthKey 按目录、结果列测量时使用的搜索查询串与测量宽度时的
// 单元格尺寸标识被测量的封面卡片列。结果列没有目录路径，靠查询串区分
// 不同的结果集。
type columnWidthKey struct {
	path         string
	isSearch     bool
	query        string
	cellW, cellH int
}

// columnWidthEntry is one cached column width. It counts the entries it
// measured and reports whether every one of them already had its tags.
//
// columnWidthEntry 是一条缓存的列宽，记录测量时的条目数与标签是否全部就绪。
type columnWidthEntry struct {
	count    int
	width    int
	complete bool
}

// coverCardItemWidth measures the display width one cover card entry needs.
// The second result reports that the entry still waits for its tags, so the
// width it returns is a placeholder.
//
// coverCardItemWidth 测量一个封面卡片条目所需的显示宽度。第二个返回值
// 报告该条目仍在等待标签，此时返回的宽度只是占位值。
func (p *Library) coverCardItemWidth(fullPath string, isDir bool, cellW, cellH int) (int, bool) {
	coverW := coverCardCellWidth(cellW, cellH)
	line1, line2, pending := p.app.coverCardText(fullPath, isDir)
	return coverW + 4 + max(displayWidth(line1), displayWidth(line2)), pending
}

// coverCardColumnWidth measures the display width one column needs for its
// cover card rows from the actual display lines. The screen shows only a few
// cards, but the width has to cover the widest entry of the whole column.
// Measuring every entry on every frame would read the tags of a thousand song
// folders again and again, so a column keeps its measured width once every
// entry of it has its tags and the listing stays the same size. While the
// background reads run the width refines as before.
//
// coverCardColumnWidth 按实际显示文本测量一列封面卡片行所需的宽度。
// 屏幕只画得下几张卡片，但宽度要覆盖整列最宽的条目。每帧都重测每个条目
// 会反复读取上千首歌曲的标签，因此当一列全部条目标签就绪且列表大小未变时
// 保留测得的宽度。后台读取进行期间宽度仍照原有方式逐步精确。
func (p *Library) coverCardColumnWidth(col libraryColumn, cellW, cellH int) int {
	key := columnWidthKey{path: col.path, isSearch: col.isSearch, query: p.searchQuery, cellW: cellW, cellH: cellH}
	count := columnItemCount(col)
	if cached, ok := p.columnWidthCache[key]; ok && cached.count == count && cached.complete {
		return cached.width
	}
	width := 1
	complete := true
	for i := range count {
		itemWidth, waiting := p.coverCardItemWidth(columnItemPath(col, i), p.columnItemIsDir(col, i), cellW, cellH)
		width = max(width, itemWidth)
		complete = complete && !waiting
	}
	p.columnWidthCache[key] = columnWidthEntry{count: count, width: width, complete: complete}
	return width
}

// entryPathsInRange returns the entry paths of one column row range.
//
// entryPathsInRange 返回一列行范围内的条目路径。
func entryPathsInRange(col libraryColumn, from, to int) []string {
	count := columnItemCount(col)
	if from < 0 {
		from = 0
	}
	if from > count {
		from = count
	}
	if to > count {
		to = count
	}
	if to < from {
		to = from
	}
	paths := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		paths = append(paths, columnItemPath(col, i))
	}
	return paths
}

// drawCoverCardEntry draws one column entry as a three-row cover card inside
// the given column: the cover sits left and spans two thirds of a row beyond
// the two text rows so consecutive covers keep a small gap. rowShift moves the
// card down when a separator line takes a row above it. The dim variant
// darkens cover and text for the ancestor and preview columns.
//
// drawCoverCardEntry 把一个列条目绘制为列内三行封面卡片：封面居左并比
// 两行文本高出三分之二行，上下封面之间保留小间隙。分隔线占行时 rowShift
// 把卡片下移。暗化版本为祖先列与预览列调暗封面与文本。
func (p *Library) drawCoverCardEntry(buf *strings.Builder, geom columnGeometry, itemRow, rowShift, topPad, entryIdx int, dim bool, cellW, cellH int) {
	col := geom.col
	y := 3 + itemRow*3 + rowShift + topPad
	canvasY := y - 1
	if entryIdx < 0 || entryIdx >= columnItemCount(col) {
		for row := range 3 {
			fmt.Fprintf(buf, "\x1b[%d;%dH%s", y+row, geom.x, strings.Repeat(" ", geom.width))
		}
		return
	}
	fullPath := columnItemPath(col, entryIdx)
	isDir := p.columnItemIsDir(col, entryIdx)
	line1, line2, _ := p.app.coverCardText(fullPath, isDir)

	style := "\x1b[0m"
	prefix := "  "
	if isDir {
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
	l1 := truncateWithEllipsis(prefix+line1, textW)
	l2 := truncateWithEllipsis(strings.Repeat(" ", displayWidth(prefix))+line2, textW)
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

// coverCardSongRows reports whether a cover card column draws song cards
// below the separator on one list row.
//
// coverCardSongRows 判断封面卡片列在某个列表行是否绘制分隔线下的歌曲卡片。
func coverCardSongRows(col libraryColumn, row, topPad int) bool {
	count := columnItemCount(col)
	if !(col.isSearch && col.dirCount > 0 && col.dirCount < count) {
		return false
	}
	for idx := max(col.dirCount, col.offset); idx < count; idx++ {
		base := (idx-col.offset)*3 + 2 + topPad
		if row >= base-1 && row <= base+2 {
			return true
		}
	}
	return false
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
	lastIdx := len(geoms) - 1
	previewX := p.previewAnchorX(lastGeom)
	visibleItems := listHeight / 3
	topPad := coverCardTopPad(listHeight)
	cellW, cellH := terminalCellSize()

	songEdge := w - 1
	if sepRow := p.searchSepListRow(lastGeom.col, listHeight, topPad); sepRow >= 0 {
		songEdge = p.rowRightEdge(geoms, preview, lastIdx, sepRow, w, topPad)
	}
	var buf strings.Builder
	for row := range listHeight {
		clearX := previewX
		if coverCardSongRows(lastGeom.col, row, topPad) {
			clearX = max(clearX, songEdge+1)
		}
		fmt.Fprintf(&buf, "\x1b[%d;%dH\x1b[K", row+3, clearX)
	}
	if preview != nil {
		for item := range visibleItems {
			if preview.col.offset+item >= columnItemCount(preview.col) {
				break
			}
			p.drawCoverCardEntry(&buf, *preview, item, 0, topPad, preview.col.offset+item, true, cellW, cellH)
		}
	}
	total := len(p.entries)
	offset := p.offset
	if p.searchQuery != "" {
		total = len(p.filteredSongPaths)
		offset = p.searchOffset
	}
	buf.WriteString(p.drawScrollbar(listHeight, visibleItems, total, offset))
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
			col.offset = max(0, min(col.offset, max(columnItemCount(*col)-visibleItems, 0)))
		}
	}
	topPad := coverCardTopPad(listHeight)
	cellW, cellH := terminalCellSize()

	var buf strings.Builder
	for row := range listHeight {
		fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[K", row+3)
	}
	songEdge := w - 1
	for i, geom := range geoms {
		if geom.col.isSearch {
			if sepRow := p.searchSepListRow(geom.col, listHeight, topPad); sepRow >= 0 {
				songEdge = p.rowRightEdge(geoms, preview, i, sepRow, w, topPad)
			}
		}
	}
	for i, geom := range geoms {
		p.drawCoverCardColumn(&buf, geom, i != last, topPad, cellW, cellH, listHeight, songEdge)
	}
	if preview != nil {
		for item := range visibleItems {
			if preview.col.offset+item >= columnItemCount(preview.col) {
				break
			}
			p.drawCoverCardEntry(&buf, *preview, item, 0, topPad, preview.col.offset+item, true, cellW, cellH)
		}
	}
	cur := geoms[last].col
	paths := entryPathsInRange(cur, cur.offset-visibleItems, cur.offset)
	paths = append(paths, entryPathsInRange(cur, cur.offset+visibleItems, cur.offset+visibleItems*2)...)
	p.app.prefetchCoverCards(paths, cellW, cellH, true, p.sortMode)
	return buf.String()
}

// drawCoverCardColumn draws one column of cover cards. A search column keeps
// the folder cards above the separator line and the song cards below it; song
// cards and the separator grow to songEdge so they are cut only where a
// neighbour actually draws.
//
// drawCoverCardColumn 绘制一列封面卡片。搜索列保持文件夹卡片在分隔线上方、
// 歌曲卡片在下方；歌曲卡片与分隔线延伸到 songEdge，
// 仅在相邻列实际绘制处才截断。
func (p *Library) drawCoverCardColumn(buf *strings.Builder, geom columnGeometry, dim bool, topPad, cellW, cellH, listHeight, songEdge int) {
	col := geom.col
	count := columnItemCount(col)
	hasSep := col.isSearch && col.dirCount > 0 && col.dirCount < count
	for idx := col.offset; idx < count; idx++ {
		shift := 0
		if hasSep && idx >= col.dirCount {
			shift = 2
		}
		itemRow := idx - col.offset
		y := 3 + itemRow*3 + shift + topPad
		if y+1 > listHeight+2 {
			break
		}
		cardGeom := geom
		if hasSep {
			if shift > 0 {
				cardGeom.width = max(songEdge-geom.x+1, 1)
			} else {
				cardGeom.width = p.searchFolderWidth(col, geom.nameWidths)
			}
		}
		p.drawCoverCardEntry(buf, cardGeom, itemRow, shift, topPad, idx, dim, cellW, cellH)
	}
	if hasSep {
		sepY := 3 + (col.dirCount-col.offset)*3 + topPad
		if sepY >= 3 && sepY <= listHeight+2 {
			sepStyle := "\x1b[90m"
			if dim {
				sepStyle += "\x1b[2m"
			}
			fmt.Fprintf(buf, "\x1b[%d;%dH%s%s\x1b[0m", sepY, geom.x, sepStyle, strings.Repeat("─", max(songEdge-geom.x+1, 1)))
		}
	}
}

// coverCardRowHasContent reports whether a cover card column draws anything on
// one list row: a cover, a text row, the erase gap or the separator line.
//
// coverCardRowHasContent 判断封面卡片列在某个列表行是否绘制内容：
// 封面、文本行、擦除间隙或分隔线行。
func (p *Library) coverCardRowHasContent(col libraryColumn, row, topPad int) bool {
	count := columnItemCount(col)
	hasSep := col.isSearch && col.dirCount > 0 && col.dirCount < count
	if hasSep && row == (col.dirCount-col.offset)*3+topPad {
		return true
	}
	for idx := col.offset; idx < count; idx++ {
		shift := 0
		if hasSep && idx >= col.dirCount {
			shift = 2
		}
		base := (idx-col.offset)*3 + shift + topPad
		if row >= base-1 && row <= base+2 {
			return true
		}
	}
	return false
}
