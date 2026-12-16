package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"bm/search"

	"golang.org/x/term"
)

// LibraryEntry holds enriched information about a file or directory in the library.
//
// LibraryEntry 保存媒体库中文件或目录的丰富信息。
type LibraryEntry struct {
	entry os.DirEntry
	info  os.FileInfo
	isDir bool // True if it's a directory or a symlink to a directory. / 如果是目录或指向目录的符号链接，则为true。
}

// browsePosition remembers where a folder was scrolled to and which entry the
// cursor sat on, so re-entering or previewing it shows the same window.
//
// browsePosition 记住文件夹浏览时的滚动窗口和光标位置，
// 重新进入或预览时呈现同样的画面。
type browsePosition struct {
	cursor int
	offset int
}

// searchReturnState stores the search view state to restore when the user exits
// a directory that was entered from the search results.
//
// searchReturnState 保存从搜索结果进入目录后退出该目录时需要恢复的搜索视图状态。
type searchReturnState struct {
	browsePath  string
	enteredPath string
	query       string
	cursor      int
	offset      int
	results     []string
	dirCount    int
}

// Library browses the music directory and adds songs to the playlist.
//
// Library 浏览音乐目录并将歌曲添加到播放列表。
type Library struct {
	app *App

	entries             []LibraryEntry // All entries in the current directory. / 当前目录中的所有条目。
	currentPath         string
	initialPath         string // The starting path provided to the application. / 提供给应用程序的起始路径。
	cursor              int
	selected            map[string]bool // Use file path as key for persistent selection. / 使用文件路径作为持久选择的键。
	offset              int             // For scrolling the view. / 用于滚动视图。
	pathHistory         map[string]browsePosition
	columns             []libraryColumn
	previewEntriesCache map[string][]LibraryEntry
	isSearching         bool
	searchQuery         string
	// searchInputPos is the caret position inside the search input, counted
	// in runes.
	//
	// searchInputPos 是搜索输入框内的光标位置，以字符计。
	searchInputPos int
	// searchCursor is the UI cursor on the search results.
	//
	// searchCursor 是搜索结果上的UI光标。
	searchCursor int
	// searchOffset is the scroll offset of the search results.
	//
	// searchOffset 是搜索结果的滚动偏移。
	searchOffset int
	// searchReturns stacks the saved search states of directories entered from
	// the search results.
	//
	// searchReturns 堆叠保存从搜索结果进入目录时暂存的搜索状态。
	searchReturns     []searchReturnState
	globalFileCache   []string // Cache of all audio file paths. / 所有音频文件路径的缓存。
	globalDirSet      map[string]bool
	filteredSongPaths []string // Results of the current search. / 当前搜索的结果。
	searchEngine      *search.Engine
	searchDirCount    int             // Number of dirs in filtered results, for separator. / 筛选结果中目录数量，用于分割线。
	dirSelectionCache map[string]bool // Cache for directory partial selection state. / 目录部分选择状态的缓存。

	// columnWidthCache memoizes the measured width of the cover card columns.
	// An entry stays usable once every entry of its column has its tags and the
	// listing keeps the same size, so a cursor move in a large directory no
	// longer measures a thousand song names per frame.
	//
	// columnWidthCache 缓存封面卡片列测得的宽度。当一列全部条目的标签
	// 就绪且列表大小未变时该条目保持可用，使大目录内的光标移动不再每帧
	// 测量上千个歌名。
	columnWidthCache map[columnWidthKey]columnWidthEntry

	// sortMode is the active sort order of the browsing lists:
	// 0 = default, 1 = modified time newest first, 2 = selected first.
	//
	// sortMode 是浏览列表的排序方式：0 = 默认，1 = 按修改时间新的在上，2 = 选中的在上。
	sortMode int
	// sortModeHint keeps the sort mode visible in the footer instead of the
	// path for a fixed duration after a switch.
	//
	// sortModeHint 在切换后让排序方式在页脚代替路径显示一段固定时长。
	sortModeHint hintDeadline
	// nameDisplayMode is the active song name display mode of the browsing
	// lists: 0 = default, 1 = hide extension, 2 = align, 3 = title first,
	// 4 = title first with align.
	//
	// nameDisplayMode 是浏览列表的歌曲名显示模式：0 = 默认，1 = 隐藏后缀，
	// 2 = 对齐，3 = 歌名在前，4 = 歌名在前且对齐。
	nameDisplayMode int
	// nameDisplayHint keeps the name display mode visible in the footer
	// instead of the path for a fixed duration after a switch.
	//
	// nameDisplayHint 在切换后让歌曲名显示模式在页脚代替路径显示一段固定时长。
	nameDisplayHint hintDeadline

	// cacheRefreshing marks that a background rebuild of the global cache is
	// in flight, so at most one runs at a time.
	//
	// cacheRefreshing 表示全局缓存的后台重建正在进行，
	// 保证同一时间至多运行一次。
	cacheRefreshing bool

	lastRemoveTime time.Time // Debounce mechanism for removing currently playing song. / 移除当前播放歌曲的防抖机制。
}

// NewLibrary creates a new instance of Library.
//
// NewLibrary 创建一个新的 Library 实例。
func NewLibrary(app *App) *Library {
	return &Library{
		app:               app,
		currentPath:       ".",
		initialPath:       ".",
		sortMode:          initialSortMode(),
		nameDisplayMode:   initialNameDisplayMode(true),
		selected:          make(map[string]bool),
		pathHistory:       make(map[string]browsePosition),
		dirSelectionCache: make(map[string]bool),
		columnWidthCache:  make(map[columnWidthKey]columnWidthEntry),
		lastRemoveTime:    time.Time{},
		searchEngine:      search.New(),
	}
}

// NewLibraryWithPath creates a new instance of Library with a specific starting path.
//
// NewLibraryWithPath 使用特定的起始路径创建一个新的 Library 实例。
func NewLibraryWithPath(app *App, startPath string) *Library {
	selectedSongs := make(map[string]bool)
	for _, songPath := range app.Playlist {
		selectedSongs[songPath] = true
	}

	return &Library{
		app:               app,
		currentPath:       filepath.Clean(startPath),
		initialPath:       filepath.Clean(startPath),
		sortMode:          initialSortMode(),
		nameDisplayMode:   initialNameDisplayMode(true),
		selected:          selectedSongs,
		pathHistory:       make(map[string]browsePosition),
		dirSelectionCache: make(map[string]bool),
		columnWidthCache:  make(map[columnWidthKey]columnWidthEntry),
		lastRemoveTime:    time.Time{},
		searchEngine:      search.New(),
	}
}

// clearListCaches drops every cache that depends on the directory listings,
// including the measured column widths.
//
// clearListCaches 删除依赖目录列表的全部缓存，包括测得的列宽。
func (p *Library) clearListCaches() {
	p.previewEntriesCache = nil
	p.columnWidthCache = make(map[columnWidthKey]columnWidthEntry)
}

// initialSortMode resolves the sort mode used at startup: the memory mode
// restores the saved choice, anything else uses the configured mode.
//
// initialSortMode 解析启动时的排序方式：记忆模式恢复已保存的选择，
// 其他取值直接使用配置的模式。
func initialSortMode() int {
	if GlobalConfig.App.DefaultSort == 3 {
		saved, err := LoadSort()
		if err != nil {
			l.Warnf("could not load saved sort: %v\n\n警告: 无法加载已保存的排序方式: %v", err, err)
		} else {
			return saved
		}
	}
	return resolveSortMode(GlobalConfig.App.DefaultSort)
}

// sortModeName returns the footer name of a sort mode.
//
// sortModeName 返回排序方式在页脚显示的名称。
func sortModeName(mode int) string {
	switch mode {
	case 1:
		return "time"
	case 2:
		return "selected"
	}
	return "default"
}

// sortEntries sorts one directory listing by the active sort mode.
// Directories always stay above files. Inside each group the default order
// is by name, the time order puts the newest modification first and the
// selected order puts entries with any selected song first.
//
// sortEntries 按当前排序方式排列一个目录的条目。目录始终在文件上方。
// 组内默认按名称排序；按时间排序时修改时间新的在前；
// 按选中排序时含任意选中歌曲的条目在前。
func (p *Library) sortEntries(path string, entries []LibraryEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].isDir != entries[j].isDir {
			return entries[i].isDir
		}
		nameI := strings.ToLower(entries[i].entry.Name())
		nameJ := strings.ToLower(entries[j].entry.Name())
		if p.sortMode == 1 {
			timeI := entries[i].info.ModTime()
			timeJ := entries[j].info.ModTime()
			if !timeI.Equal(timeJ) {
				return timeI.After(timeJ)
			}
		}
		if p.sortMode == 2 {
			selI := p.entrySelected(path, entries[i])
			selJ := p.entrySelected(path, entries[j])
			if selI != selJ {
				return selI
			}
		}
		return nameI < nameJ
	})
}

// entrySelected reports whether the entry counts as selected for the
// selected sort: a file is selected when it is in the playlist, a directory
// when any song under it is.
//
// entrySelected 报告条目在按选中排序时是否算已选：文件在播放列表中即已选，
// 目录下有任意歌曲已选即算已选。
func (p *Library) entrySelected(path string, entry LibraryEntry) bool {
	fullPath := filepath.Join(path, entry.entry.Name())
	if !entry.isDir {
		return p.selected[fullPath]
	}
	if cached, ok := p.dirSelectionCache[fullPath]; ok {
		return cached
	}
	selected := p.dirHasSelection(fullPath)
	p.dirSelectionCache[fullPath] = selected
	return selected
}

// resortEntries re-applies the sort mode to the visible listings and keeps
// the cursors inside range.
//
// resortEntries 对可见列表重新应用排序方式，并把光标保持在范围内。
func (p *Library) resortEntries() {
	p.sortEntries(p.currentPath, p.entries)
	p.cursor = min(p.cursor, max(len(p.entries)-1, 0))
	p.offset = min(p.offset, p.cursor)
	for i := range p.columns {
		col := &p.columns[i]
		if col.isSearch {
			continue
		}
		p.sortEntries(col.path, col.entries)
		col.cursor = min(col.cursor, max(len(col.entries)-1, 0))
		col.offset = min(col.offset, col.cursor)
	}
	p.clearListCaches()
}

// cycleSortMode switches to the next sort mode, remembers the choice for the
// memory mode and shows the new mode in the footer.
//
// cycleSortMode 切换到下一个排序方式，为记忆模式保存该选择，并在页脚显示新模式。
func (p *Library) cycleSortMode() {
	name := entryNameAt(p.entries, p.cursor)
	p.sortMode = (p.sortMode + 1) % 3
	if err := SaveSort(p.sortMode); err != nil {
		l.Warnf("failed to save sort mode: %v\n\n警告: 保存排序方式失败: %v", err, err)
	}
	p.resortEntries()
	p.cursor = indexOfEntryName(p.entries, name, p.cursor)
	p.sortModeHint.start(sortModeHintDuration)
	p.nameDisplayHint.stop()
}

// cycleNameDisplayMode switches to the next song name display mode, remembers
// the choice for the memory mode and shows the new mode in the footer. The
// sync option keeps the PlayList on the same mode.
//
// cycleNameDisplayMode 切换到下一个歌曲名显示模式，为记忆模式保存该选择，
// 并在页脚显示新模式。同步选项开启时播放列表跟随同一模式。
func (p *Library) cycleNameDisplayMode() {
	p.app.applyNameDisplayMode(true, nextNameDisplayMode(p.nameDisplayMode))
	p.nameDisplayHint.start(nameDisplayDuration)
	p.sortModeHint.stop()
}

// scanDirectory reads the contents of a directory, filters for audio files and directories,
// sorts them, and populates the entries list. It also handles symlinks.
//
// scanDirectory 读取目录内容，筛选音频文件和目录，对它们进行排序，并填充到条目列表中。它还能处理符号链接。
func (p *Library) scanDirectory(path string) {
	if p.currentPath != "" {
		p.pathHistory[p.currentPath] = browsePosition{cursor: p.cursor, offset: p.offset}
	}

	p.entries = make([]LibraryEntry, 0)
	p.currentPath = path

	saved, exists := p.pathHistory[path]
	if !exists {
		saved = browsePosition{}
	}

	p.entries = readLibraryEntries(path)
	p.sortEntries(path, p.entries)
	p.cursor = min(saved.cursor, max(len(p.entries)-1, 0))
	p.offset = min(saved.offset, p.cursor)
	if p.cursor >= p.offset+max(len(p.entries), 1) {
		p.offset = max(p.cursor-len(p.entries)+1, 0)
	}
}

// ensureGlobalCache builds a cache of all audio files and directories if it doesn't exist.
//
// ensureGlobalCache 如果缓存不存在，则构建一个包含所有音频文件和目录的缓存。
func (p *Library) ensureGlobalCache() {
	if p.globalFileCache != nil {
		return
	}
	p.globalFileCache, p.globalDirSet, p.searchEngine = buildGlobalCache(p.initialPath)
}

// buildGlobalCache walks the library tree and collects every audio file and
// every directory that contains audio except the library root itself, together
// with a search index built from them.
//
// buildGlobalCache 遍历媒体库树，收集全部音频文件和含音频的目录（音乐根目录
// 本身除外），并返回基于它们构建的搜索索引。
func buildGlobalCache(root string) ([]string, map[string]bool, *search.Engine) {

	allAudioFiles := make(map[string]bool)
	dirWithAudio := make(map[string]bool)
	visited := make(map[string]bool)

	var walk func(string)
	walk = func(dirPath string) {
		realPath, err := filepath.EvalSymlinks(dirPath)
		if err != nil {
			realPath = dirPath
		}
		if visited[realPath] {
			return
		}
		visited[realPath] = true

		files, err := os.ReadDir(dirPath)
		if err != nil {
			return
		}

		for _, file := range files {
			entryPath := filepath.Join(dirPath, file.Name())
			info, err := file.Info()
			if err != nil {
				continue
			}

			isDir := info.IsDir()
			if info.Mode()&os.ModeSymlink != 0 {
				statInfo, statErr := os.Stat(entryPath)
				if statErr == nil {
					isDir = statInfo.IsDir()
				} else {
					continue
				}
			}

			if isDir {
				walk(entryPath)
			} else if isAudioFile(file.Name()) {
				allAudioFiles[entryPath] = true
				tempPath := entryPath
				for {
					tempPath = filepath.Dir(tempPath)
					absTemp, errT := filepath.Abs(tempPath)
					absInitial, errI := filepath.Abs(root)
					if errT != nil || errI != nil || absTemp < absInitial {
						break
					}
					if absTemp == absInitial {
						break
					}
					dirWithAudio[tempPath] = true
				}
			}
		}
	}

	walk(root)

	cache := make([]string, 0, len(allAudioFiles)+len(dirWithAudio))
	for path := range allAudioFiles {
		cache = append(cache, path)
	}
	for path := range dirWithAudio {
		cache = append(cache, path)
	}
	engine := search.New()
	engine.BuildFromPaths(cache)
	return cache, dirWithAudio, engine
}

// refreshBrowsing re-reads the visible directory listings after files changed
// on disk, keeps the cursor on the same entry and reports whether anything
// visible changed. Search results are refreshed together with the global
// cache instead.
//
// refreshBrowsing 在磁盘文件变化后重读可见的目录列表，光标保持在原条目上，
// 返回可见内容是否有变化。搜索结果改随全局缓存一起刷新。
func (p *Library) refreshBrowsing() bool {
	if p.searchQuery != "" {
		return false
	}

	if !dirExists(p.currentPath) {
		for !dirExists(p.currentPath) && p.popColumn() {
		}
		if !dirExists(p.currentPath) {
			return false
		}
		p.scanDirectory(p.currentPath)
		p.clearListCaches()
		return true
	}

	oldName := entryNameAt(p.entries, p.cursor)
	newEntries := readLibraryEntries(p.currentPath)
	p.sortEntries(p.currentPath, newEntries)
	changed := !entriesEqual(p.entries, newEntries)
	if changed {
		p.entries = newEntries
		p.cursor = indexOfEntryName(newEntries, oldName, p.cursor)
		p.offset = min(p.offset, p.cursor)
		p.clearListCaches()
	}

	for i := range p.columns {
		col := &p.columns[i]
		if col.isSearch || !dirExists(col.path) {
			continue
		}
		colName := entryNameAt(col.entries, col.cursor)
		colEntries := readLibraryEntries(col.path)
		p.sortEntries(col.path, colEntries)
		if entriesEqual(col.entries, colEntries) {
			continue
		}
		col.entries = colEntries
		col.cursor = indexOfEntryName(colEntries, colName, col.cursor)
		col.offset = min(col.offset, col.cursor)
		changed = true
		p.clearListCaches()
	}

	return changed
}

// scheduleGlobalCacheRefresh rebuilds the global cache in a background
// goroutine. At most one rebuild runs at a time and the result is applied on
// the main thread through the action queue.
//
// scheduleGlobalCacheRefresh 在后台 goroutine 中重建全局缓存。同一时间至多
// 运行一次重建，结果经操作队列在主线程应用。
func (p *Library) scheduleGlobalCacheRefresh() {
	if p.cacheRefreshing {
		return
	}
	p.cacheRefreshing = true
	root := p.initialPath
	go func() {
		cache, dirSet, engine := buildGlobalCache(root)
		select {
		case p.app.actionQueue <- func() { p.applyGlobalCache(cache, dirSet, engine) }:
		case <-p.app.quitChan:
		}
	}()
}

// applyGlobalCache swaps in a rebuilt global cache, refreshes the search
// results and drops stale paths from saved search state. The page is redrawn
// only when something visible changed.
//
// applyGlobalCache 换入重建的全局缓存，刷新搜索结果，并清除保存的搜索状态中
// 已失效的路径。仅在可见内容变化时重绘页面。
func (p *Library) applyGlobalCache(cache []string, dirSet map[string]bool, engine *search.Engine) {
	p.cacheRefreshing = false
	p.globalFileCache = cache
	p.globalDirSet = dirSet
	p.searchEngine = engine

	changed := false
	if p.searchQuery != "" {
		cursorPath := ""
		if p.searchCursor >= 0 && p.searchCursor < len(p.filteredSongPaths) {
			cursorPath = p.filteredSongPaths[p.searchCursor]
		}
		oldResults := p.filteredSongPaths
		p.filterSongs()
		if cursorPath != "" {
			if idx := slices.Index(p.filteredSongPaths, cursorPath); idx >= 0 {
				p.searchCursor = idx
			}
		}
		p.clampSearchCursor()
		if !slices.Equal(oldResults, p.filteredSongPaths) {
			changed = true
		}
	}

	for i := range p.searchReturns {
		pruned := filterExistingPaths(p.searchReturns[i].results)
		if len(pruned) != len(p.searchReturns[i].results) {
			changed = true
		}
		p.searchReturns[i].results = pruned
	}
	for i := range p.columns {
		col := &p.columns[i]
		if !col.isSearch {
			continue
		}
		pruned := filterExistingPaths(col.items)
		if len(pruned) != len(col.items) {
			changed = true
		}
		col.items = pruned
		col.dirCount = 0
		for _, item := range col.items {
			if dirExists(item) {
				col.dirCount++
			}
		}
		if col.cursor >= len(col.items) {
			col.cursor = max(len(col.items)-1, 0)
		}
		if col.cursor < 0 {
			col.cursor = 0
		}
		col.offset = min(col.offset, col.cursor)
	}

	if changed {
		p.app.refreshCurrentView()
	}
}

// filterSongs updates filteredSongPaths based on the searchQuery.
//
// filterSongs 根据 searchQuery 更新 filteredSongPaths。
func (p *Library) filterSongs() {
	if p.searchQuery == "" {
		p.filteredSongPaths = nil
		p.scanDirectory(p.currentPath)
		return
	}

	p.ensureGlobalCache()
	query := p.searchEngine.Prepare(p.searchQuery)
	type scoredItem struct {
		path     string
		score    float64
		isDir    bool
		itemName string
	}
	var scoredItems []scoredItem

	for _, path := range p.globalFileCache {
		score := p.searchEngine.ScorePrepared(query, path)
		if score > 0 {
			scoredItems = append(scoredItems, scoredItem{
				path:     path,
				score:    score,
				isDir:    p.globalDirSet[path],
				itemName: filepath.Base(path),
			})
		}
	}

	sort.Slice(scoredItems, func(i, j int) bool {
		if scoredItems[i].isDir != scoredItems[j].isDir {
			return scoredItems[i].isDir
		}
		if math.Abs(scoredItems[i].score-scoredItems[j].score) > 0.0001 {
			return scoredItems[i].score > scoredItems[j].score
		}
		return strings.ToLower(scoredItems[i].itemName) < strings.ToLower(scoredItems[j].itemName)
	})

	maxDirs := GlobalConfig.App.MaxSearchDirs
	if maxDirs <= 0 {
		maxDirs = 15
	}

	p.filteredSongPaths = make([]string, 0, len(scoredItems))
	p.searchDirCount = 0
	for _, scored := range scoredItems {
		if scored.isDir && p.searchDirCount >= maxDirs {
			continue
		}
		p.filteredSongPaths = append(p.filteredSongPaths, scored.path)
		if scored.isDir {
			p.searchDirCount++
		}
	}
	p.clampSearchCursor()
}

// clampSearchCursor keeps the search cursor within the bounds of the filtered results.
//
// clampSearchCursor 将搜索光标保持在过滤结果的范围内。
func (p *Library) clampSearchCursor() {
	if p.searchCursor >= len(p.filteredSongPaths) {
		p.searchCursor = max(len(p.filteredSongPaths)-1, 0)
	}
	if p.searchCursor < 0 {
		p.searchCursor = 0
	}
}

// Init initializes the library by scanning the starting directory.
//
// Init 通过扫描起始目录来初始化媒体库。
func (p *Library) Init() {
	if !GlobalConfig.App.LibrarySearchPersist {
		p.clearSearchState()
	}
	p.scanDirectory(p.currentPath)
}

// clearSearchState drops the search view so the page opens on the directory
// listing of its current path. The stack of saved search returns goes too, because
// a stack left behind would send the escape key back into a search the reader no
// longer sees and leave him without a way to tell where he landed.
//
// clearSearchState 清除搜索视图，让页面在当前路径的目录列表上打开。
// 保存的搜索返回栈一并清除，因为留下的栈会让退出键跳回读者已经看不到的搜索，
// 让他无法判断自己到了哪里。
func (p *Library) clearSearchState() {
	p.isSearching = false
	p.searchInputPos = 0
	p.searchQuery = ""
	p.searchCursor = 0
	p.searchOffset = 0
	p.searchDirCount = 0
	p.searchReturns = nil
	p.filteredSongPaths = nil
}

// handleSearchInput handles keystrokes when in search input mode.
//
// handleSearchInput 处理搜索输入模式下的按键。
func (p *Library) handleSearchInput(key rune) {
	runes := []rune(p.searchQuery)
	if p.searchInputPos > len(runes) {
		p.searchInputPos = len(runes)
	}
	if IsKey(key, GlobalConfig.Keymap.Library.SearchMode.ConfirmSearch) {
		p.isSearching = false
	} else if IsKey(key, GlobalConfig.Keymap.Library.SearchMode.EscapeSearch) {
		p.isSearching = false
		p.searchQuery = ""
		p.searchInputPos = 0
		p.filterSongs()
	} else if IsKey(key, GlobalConfig.Keymap.Library.SearchMode.SearchBackspace) {
		if p.searchInputPos > 0 {
			p.searchQuery = string(runes[:p.searchInputPos-1]) + string(runes[p.searchInputPos:])
			p.searchInputPos--
			p.searchCursor = 0
			p.searchOffset = 0
			p.filterSongs()
		}
	} else if key == KeyDelete {
		if p.searchInputPos < len(runes) {
			p.searchQuery = string(runes[:p.searchInputPos]) + string(runes[p.searchInputPos+1:])
			p.searchCursor = 0
			p.searchOffset = 0
			p.filterSongs()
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
		p.searchCursor = 0
		p.searchOffset = 0
		p.filterSongs()
	}
}

// handleDirViewInput handles keystrokes for the directory browsing view.
//
// handleDirViewInput 处理目录浏览视图中的按键。
func (p *Library) handleDirViewInput(key rune) (Page, bool, error) {
	if IsKey(key, GlobalConfig.Keymap.Library.Sort) {
		p.cycleSortMode()
		return nil, false, nil
	}
	if IsKey(key, GlobalConfig.Keymap.Library.NameDisplay) {
		p.cycleNameDisplayMode()
		return nil, false, nil
	}
	if IsKey(key, GlobalConfig.Keymap.Library.Search) {
		p.isSearching = true
		p.searchInputPos = len([]rune(p.searchQuery))
	} else if IsKey(key, GlobalConfig.Keymap.Library.NavUp) {
		if len(p.entries) > 0 {
			oldCursor := p.cursor
			p.cursor = (p.cursor - 1 + len(p.entries)) % len(p.entries)
			return nil, p.tryFastCursorMove(oldCursor), nil
		}
	} else if IsKey(key, GlobalConfig.Keymap.Library.NavDown) {
		if len(p.entries) > 0 {
			oldCursor := p.cursor
			p.cursor = (p.cursor + 1) % len(p.entries)
			return nil, p.tryFastCursorMove(oldCursor), nil
		}
	} else if IsKey(key, GlobalConfig.Keymap.Library.NavEnterDir) {
		if p.cursor < len(p.entries) && p.entries[p.cursor].isDir {
			p.pushColumn()
			newPath := filepath.Join(p.currentPath, p.entries[p.cursor].entry.Name())
			p.scanDirectory(newPath)
		}
	} else if IsKey(key, GlobalConfig.Keymap.Library.NavExitDir) {
		p.exitDir()
	} else if IsKey(key, GlobalConfig.Keymap.Library.ToggleSelect) {
		if p.cursor < len(p.entries) {
			p.toggleSelectionForEntry(p.entries[p.cursor])
			if p.cursor < len(p.entries)-1 {
				p.cursor++
			}
		}
	} else if IsKey(key, GlobalConfig.Keymap.Library.ToggleSelectAll) {
		p.toggleSelectAll(false)
	} else if IsKey(key, GlobalConfig.Keymap.Library.PlaySong) {
		if p.cursor >= 0 && p.cursor < len(p.entries) && !p.entries[p.cursor].isDir {
			return nil, p.playKeyEntry(filepath.Join(p.currentPath, p.entries[p.cursor].entry.Name()), false), nil
		}
	}
	return nil, false, nil
}

// handleSearchViewInput handles keystrokes for the search results view.
//
// handleSearchViewInput 处理搜索结果视图中的按键。
func (p *Library) handleSearchViewInput(key rune) (Page, bool, error) {
	if IsKey(key, GlobalConfig.Keymap.Library.NameDisplay) {
		p.cycleNameDisplayMode()
		return nil, false, nil
	}
	if IsKey(key, GlobalConfig.Keymap.Library.SearchMode.EscapeSearch) {
		p.searchQuery = ""
		p.filterSongs()
	} else if IsKey(key, GlobalConfig.Keymap.Library.Search) {
		p.isSearching = true
		p.searchInputPos = len([]rune(p.searchQuery))
	} else if IsKey(key, GlobalConfig.Keymap.Library.NavUp) {
		if len(p.filteredSongPaths) > 0 {
			oldCursor := p.searchCursor
			p.searchCursor = (p.searchCursor - 1 + len(p.filteredSongPaths)) % len(p.filteredSongPaths)
			return nil, p.tryFastCursorMove(oldCursor), nil
		}
	} else if IsKey(key, GlobalConfig.Keymap.Library.NavDown) {
		if len(p.filteredSongPaths) > 0 {
			oldCursor := p.searchCursor
			p.searchCursor = (p.searchCursor + 1) % len(p.filteredSongPaths)
			return nil, p.tryFastCursorMove(oldCursor), nil
		}
	} else if IsKey(key, GlobalConfig.Keymap.Library.NavEnterDir) {
		p.enterDirFromSearchResults()
	} else if IsKey(key, GlobalConfig.Keymap.Library.ToggleSelect) {
		if p.searchCursor < len(p.filteredSongPaths) {
			path := p.filteredSongPaths[p.searchCursor]
			info, err := os.Stat(path)
			if err == nil && info.IsDir() {
				p.toggleDirSelection(path)
			} else {
				p.toggleSelection(path)
			}
			if p.searchCursor < len(p.filteredSongPaths)-1 {
				p.searchCursor++
			}
		}
	} else if IsKey(key, GlobalConfig.Keymap.Library.ToggleSelectAll) {
		p.toggleSelectAll(true)
	} else if IsKey(key, GlobalConfig.Keymap.Library.PlaySong) {
		if p.searchCursor >= 0 && p.searchCursor < len(p.filteredSongPaths) {
			path := p.filteredSongPaths[p.searchCursor]
			if !p.globalDirSet[path] {
				return nil, p.playKeyEntry(path, true), nil
			}
		}
	}
	return nil, false, nil
}

// enterDirFromSearchResults enters the directory under the cursor in the search
// results and saves the search view state to restore when the user exits it.
//
// enterDirFromSearchResults 进入搜索结果中光标所在的目录，并保存退出该目录时
// 需要恢复的搜索视图状态。
func (p *Library) enterDirFromSearchResults() {
	if p.searchCursor < 0 || p.searchCursor >= len(p.filteredSongPaths) {
		return
	}
	path := p.filteredSongPaths[p.searchCursor]
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return
	}
	p.searchReturns = append(p.searchReturns, searchReturnState{
		browsePath:  p.currentPath,
		enteredPath: path,
		query:       p.searchQuery,
		cursor:      p.searchCursor,
		offset:      p.searchOffset,
		results:     p.filteredSongPaths,
		dirCount:    p.searchDirCount,
	})
	p.pushColumn()
	p.searchQuery = ""
	p.searchCursor = 0
	p.searchOffset = 0
	p.scanDirectory(path)
}

// exitDir steps out of the current directory, or leaves a directory that was
// entered from the search results and returns to the results. It reports whether
// the view moved.
//
// exitDir 退出当前目录一层，或退出从搜索结果进入的目录并回到搜索结果。
// 返回值表示视图是否发生了移动。
func (p *Library) exitDir() bool {
	if p.exitToSearchResults() {
		return true
	}
	currentAbs, _ := filepath.Abs(p.currentPath)
	initialAbs, _ := filepath.Abs(p.initialPath)
	if currentAbs == initialAbs {
		return false
	}
	if p.popColumn() {
		if len(p.entries) == 0 {
			p.scanDirectory(p.currentPath)
		}
		return true
	}
	p.scanDirectory(filepath.Dir(p.currentPath))
	return true
}

// escapeBack performs one outward step: leave the search input, clear the
// search results or step out of a directory. It reports whether anything was
// still left to back out of.
//
// escapeBack 执行一步向外操作：退出搜索输入、清除搜索结果或退出一层目录。
// 返回值表示是否还有可后退的空间。
func (p *Library) escapeBack() bool {
	if p.isSearching {
		p.isSearching = false
		p.searchQuery = ""
		p.filterSongs()
		return true
	}
	if p.searchQuery != "" {
		p.searchQuery = ""
		p.filterSongs()
		return true
	}
	return p.exitDir()
}

// exitToSearchResults leaves a directory that was entered from the search results
// and restores the search view state saved on entry. It reports whether the
// switch happened.
//
// exitToSearchResults 退出从搜索结果进入的目录，并恢复进入时保存的搜索视图状态。
// 返回值表示是否完成了该切换。
func (p *Library) exitToSearchResults() bool {
	if len(p.searchReturns) == 0 {
		return false
	}
	top := p.searchReturns[len(p.searchReturns)-1]
	if filepath.Clean(top.enteredPath) != filepath.Clean(p.currentPath) {
		return false
	}
	p.searchReturns = p.searchReturns[:len(p.searchReturns)-1]
	p.searchQuery = top.query
	p.searchCursor = top.cursor
	p.searchOffset = top.offset
	p.filteredSongPaths = top.results
	p.searchDirCount = top.dirCount
	p.popColumn()
	p.clampSearchCursor()
	return true
}

// HandleKey routes user input based on the current mode (directory view, search results, or search input).
//
// HandleKey 根据当前模式（目录视图、搜索结果或搜索输入）路由用户输入。
func (p *Library) HandleKey(key rune) (Page, bool, error) {
	var err error
	var page Page
	redrawn := false

	if p.isSearching {
		p.handleSearchInput(key)
	} else if p.searchQuery != "" {
		page, redrawn, err = p.handleSearchViewInput(key)
	} else {
		page, redrawn, err = p.handleDirViewInput(key)
	}

	if !redrawn {
		p.View()
	}
	return page, false, err
}

// tryFastCursorMove redraws only the old and new cursor rows after a cursor move
// that keeps the view window in place. It reports whether the redraw already
// happened and only runs in differential rendering mode.
//
// tryFastCursorMove 在光标移动不改变视图窗口时只重绘新旧光标行。
// 返回值表示是否已完成重绘，仅在差分渲染模式下生效。
func (p *Library) tryFastCursorMove(oldCursor int) bool {
	if !p.app.diffRender {
		return false
	}
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		w, h = 80, 24
	}
	listHeight := h - 4

	if p.searchQuery != "" {
		return p.tryFastSearchMove(w, listHeight, oldCursor)
	}

	newOffset := min(p.cursor, p.offset)
	visibleItems := listHeight
	if p.coverCards() {
		visibleItems = listHeight / 3
	}
	if p.cursor >= newOffset+visibleItems {
		newOffset = p.cursor - visibleItems + 1
	}
	if newOffset != p.offset {
		return false
	}

	geoms, _ := p.planColumns(w, listHeight)
	if len(geoms) == 0 {
		return false
	}
	p.app.beginFrame()
	defer p.app.endFrame()
	var buf strings.Builder
	buf.WriteString(p.redrawColumnRow(geoms[len(geoms)-1], oldCursor, listHeight))
	buf.WriteString(p.redrawColumnRow(geoms[len(geoms)-1], p.cursor, listHeight))
	buf.WriteString(p.redrawPreviewArea(w, listHeight))
	fmt.Print(buf.String())
	return true
}

// tryFastSearchMove redraws only the old and new search cursor rows after a move
// that keeps the results window in place. It reports whether the redraw already
// happened.
//
// tryFastSearchMove 在光标移动不改变结果窗口时只重绘新旧光标行。
// 返回值表示是否已完成重绘。
func (p *Library) tryFastSearchMove(w, listHeight, oldCursor int) bool {
	dirCount := p.searchDirCount
	hasSep := dirCount > 0 && dirCount < len(p.filteredSongPaths)
	topPad := 0
	effectiveHeight := listHeight
	if p.coverCards() {
		topPad = coverCardTopPad(listHeight)
		effectiveHeight = listHeight / 3
		if hasSep {
			effectiveHeight = (listHeight - 1) / 3
		}
	} else if hasSep {
		effectiveHeight--
	}

	newOffset := min(p.searchCursor, p.searchOffset)
	if p.searchCursor >= newOffset+effectiveHeight {
		newOffset = p.searchCursor - effectiveHeight + 1
	}
	if newOffset != p.searchOffset {
		return false
	}

	geoms, preview := p.planColumns(w, listHeight)
	if len(geoms) == 0 {
		return false
	}
	p.app.beginFrame()
	defer p.app.endFrame()
	last := len(geoms) - 1
	songEdge := w - 1
	if sepRow := p.searchSepListRow(geoms[last].col, listHeight, topPad); sepRow >= 0 {
		songEdge = p.rowRightEdge(geoms, preview, last, sepRow, w, topPad)
	}
	var buf strings.Builder
	buf.WriteString(p.redrawSearchRow(geoms[last], oldCursor, songEdge, listHeight))
	buf.WriteString(p.redrawSearchRow(geoms[last], p.searchCursor, songEdge, listHeight))
	buf.WriteString(p.redrawPreviewArea(w, listHeight))
	fmt.Print(buf.String())
	return true
}

// collectSongsSorted collects every audio file under one directory in the
// order the library shows them: each level follows the active sort mode and
// directories stay above files.
//
// collectSongsSorted 按媒体库显示的顺序收集目录下的全部音频文件：
// 每层目录都遵循当前排序方式，目录在文件上方。
func (p *Library) collectSongsSorted(dirPath string) []string {
	var songs []string
	var walk func(string)
	walk = func(path string) {
		entries := readLibraryEntries(path)
		p.sortEntries(path, entries)
		for _, libEntry := range entries {
			entryPath := filepath.Join(path, libEntry.entry.Name())
			if libEntry.isDir {
				walk(entryPath)
			} else {
				songs = append(songs, entryPath)
			}
		}
	}
	walk(dirPath)
	return songs
}

// toggleSelectionForEntry handles selection logic for a LibraryEntry (which can be a file or directory).
//
// toggleSelectionForEntry 处理 LibraryEntry（可以是文件或目录）的选择逻辑。
func (p *Library) toggleSelectionForEntry(libEntry LibraryEntry) {
	fullPath := filepath.Join(p.currentPath, libEntry.entry.Name())
	if !libEntry.isDir {
		p.toggleSelection(fullPath)
	} else {
		p.toggleDirSelection(fullPath)
	}
	// Clear cache on selection change
	p.dirSelectionCache = make(map[string]bool)
	p.clearListCaches()
}

// toggleDirSelection toggles the selection of every song under one directory:
// when all of them are already selected it removes them, anything else adds
// them.
//
// toggleDirSelection 切换一个目录下全部歌曲的选中：全部已选时移除，
// 否则加入。
func (p *Library) toggleDirSelection(dirPath string) {
	songsInDir := p.collectSongsSorted(dirPath)

	allSelected := len(songsInDir) > 0
	for _, songPath := range songsInDir {
		if !p.selected[songPath] {
			allSelected = false
			break
		}
	}

	if allSelected {
		p.removeSongsFromPlaylistBatch(songsInDir)
	} else {
		p.addSongsToPlaylistBatch(songsInDir)
	}
	p.dirSelectionCache = make(map[string]bool)
	p.clearListCaches()
}

// playKeyEntry starts one song and adds it to the playlist when it is not in it
// yet, so this key never drops a selected song from the playlist. Only song
// entries reach it, the callers leave a directory entry alone. isSearch picks
// the jump option of the search results over the one of the browsing lists.
//
// The result reports that the page drew itself already, which the Player page
// does when it takes over the screen. The caller then skips its own repaint so
// the library view cannot paint over it.
//
// playKeyEntry 开始播放一首歌，它不在播放列表中时先加入，
// 因此该键不会把已选中的歌曲从播放列表里移除。只有歌曲条目会进入这里，
// 调用方不会把目录条目交给它。isSearch 让搜索结果用搜索结果自己的跳转配置，
// 而不是浏览列表的。
// 返回值报告页面是否已经自行绘制，播放器页面接管屏幕时就是如此。
// 调用方据此跳过自己的重绘，避免媒体库视图覆盖它。
func (p *Library) playKeyEntry(fullPath string, isSearch bool) bool {
	if !p.selected[fullPath] {
		p.toggleSelection(fullPath)
	}
	jump := GlobalConfig.App.LibraryEnterJump
	if isSearch {
		jump = GlobalConfig.App.LibrarySearchEnterJump
	}
	p.app.PlaySongWithSwitchAndRender(fullPath, jump, true)
	return jump
}

// toggleSelectAll toggles the selection for all items in the current view (directory or search results).
//
// toggleSelectAll 切换当前视图（目录或搜索结果）中所有项目的选择状态。
func (p *Library) toggleSelectAll(isSearchView bool) {
	var allSongs []string
	if isSearchView {
		allSongs = p.filteredSongPaths
	} else {
		for _, libEntry := range p.entries {
			fullPath := filepath.Join(p.currentPath, libEntry.entry.Name())
			if !libEntry.isDir {
				allSongs = append(allSongs, fullPath)
			} else {
				allSongs = append(allSongs, p.collectSongsSorted(fullPath)...)
			}
		}
	}

	if len(allSongs) == 0 {
		return
	}

	allCurrentlySelected := true
	for _, songPath := range allSongs {
		if !p.selected[songPath] {
			allCurrentlySelected = false
			break
		}
	}

	if allCurrentlySelected {
		p.removeSongsFromPlaylistBatch(allSongs)
	} else {
		p.addSongsToPlaylistBatch(allSongs)
	}
	// Clear cache on selection change
	p.dirSelectionCache = make(map[string]bool)
	p.clearListCaches()
}

// toggleSelection adds or removes a file path from the selection and playlist.
//
// toggleSelection 从选择和播放列表中添加或删除文件路径。
func (p *Library) toggleSelection(path string) {
	if p.selected[path] {
		delete(p.selected, path)
		p.removeSongFromPlaylist(path)
	} else {
		p.selected[path] = true
		found := slices.Contains(p.app.Playlist, path)
		if !found {
			p.app.setPlaylist(append(p.app.Playlist, path))
			if len(p.app.Playlist) == 1 {
				p.app.PlaySongWithSwitchAndRender(path, false, false)
			}
		}
	}
	// Clear cache on selection change
	p.dirSelectionCache = make(map[string]bool)
	p.clearListCaches()
	p.resortEntries()
	if err := SavePlaylist(p.app.Playlist, p.initialPath); err != nil {
		l.Warnf("failed to save playlist: %v\n\n警告: 保存播放列表失败: %v", err, err)
	}
}

// removeSongFromPlaylist removes a song path from the app's playlist.
//
// removeSongFromPlaylist 从应用的播放列表中删除一个歌曲路径。
func (p *Library) removeSongFromPlaylist(songPath string) {
	for i, s := range p.app.Playlist {
		if s == songPath {
			wasPlayingSong := (p.app.playingSongPath() == songPath)

			// 防抖机制：防止快速连续移除当前播放的歌曲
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

			p.app.setPlaylist(append(p.app.Playlist[:i], p.app.Playlist[i+1:]...))

			p.app.removeFromPlayHistory(songPath)

			if len(p.app.Playlist) == 0 {
				p.app.stopPlaybackAndClear()
			} else if wasPlayingSong {
				// 如果移除的是正在播放的歌曲，播放下一首
				nextIndex := i
				if nextIndex >= len(p.app.Playlist) {
					nextIndex = len(p.app.Playlist) - 1
				}
				p.app.PlaySongWithSwitchAndRender(p.app.Playlist[nextIndex], false, false)
			}

			return
		}
	}
}

// addSongsToPlaylistBatch adds a batch of songs to the playlist in a single
// update and starts playback only when the playlist was empty.
//
// addSongsToPlaylistBatch 一次性向播放列表批量添加歌曲，
// 仅在播放列表为空时启动播放。
func (p *Library) addSongsToPlaylistBatch(songPaths []string) {
	if len(songPaths) == 0 {
		return
	}

	existing := make(map[string]bool, len(p.app.Playlist))
	for _, songPath := range p.app.Playlist {
		existing[songPath] = true
	}

	newPlaylist := append([]string(nil), p.app.Playlist...)
	changed := false
	for _, songPath := range songPaths {
		if p.selected[songPath] {
			continue
		}
		p.selected[songPath] = true
		changed = true
		if !existing[songPath] {
			existing[songPath] = true
			newPlaylist = append(newPlaylist, songPath)
		}
	}
	if !changed {
		return
	}

	wasEmpty := len(p.app.Playlist) == 0
	p.app.setPlaylist(newPlaylist)
	p.dirSelectionCache = make(map[string]bool)
	p.clearListCaches()
	p.resortEntries()
	if err := SavePlaylist(p.app.Playlist, p.initialPath); err != nil {
		l.Warnf("failed to save playlist: %v\n\n警告: 保存播放列表失败: %v", err, err)
	}
	if wasEmpty && len(newPlaylist) > 0 {
		startIndex := 0
		if p.app.randomStartPreferred() {
			startIndex = p.app.pickRandomIndex("")
		}
		p.app.PlaySongWithSwitchAndRender(newPlaylist[startIndex], false, false)
	}
}

// removeSongsFromPlaylistBatch removes a batch of songs from the playlist in a
// single update and switches playback at most once when the current song is
// part of the batch. The next song is chosen from the playlist after the whole
// batch is gone, so removed songs never become candidates.
//
// removeSongsFromPlaylistBatch 一次性从播放列表批量移除歌曲，
// 当前播放歌曲在批次中时最多只切换一次播放，下一首从移除后的播放列表中选取，
// 被移除的歌曲不会再成为候选项。
func (p *Library) removeSongsFromPlaylistBatch(songPaths []string) {
	if len(songPaths) == 0 {
		return
	}

	toRemove := make(map[string]bool, len(songPaths))
	for _, songPath := range songPaths {
		toRemove[songPath] = true
	}

	playingPath := p.app.playingSongPath()
	playingIndex := -1
	for i, songPath := range p.app.Playlist {
		if songPath == playingPath {
			playingIndex = i
			break
		}
	}
	wasPlayingRemoved := playingIndex >= 0 && toRemove[playingPath]

	keptBefore := 0
	newPlaylist := make([]string, 0, len(p.app.Playlist))
	for i, songPath := range p.app.Playlist {
		if toRemove[songPath] {
			continue
		}
		if playingIndex >= 0 && i < playingIndex {
			keptBefore++
		}
		newPlaylist = append(newPlaylist, songPath)
	}

	changed := len(newPlaylist) != len(p.app.Playlist)
	for _, songPath := range songPaths {
		if p.selected[songPath] {
			delete(p.selected, songPath)
			changed = true
		}
	}
	if !changed {
		return
	}

	p.dirSelectionCache = make(map[string]bool)
	p.clearListCaches()
	p.resortEntries()
	p.app.setPlaylist(newPlaylist)
	for _, songPath := range songPaths {
		p.app.removeFromPlayHistory(songPath)
	}
	if err := SavePlaylist(p.app.Playlist, p.initialPath); err != nil {
		l.Warnf("failed to save playlist: %v\n\n警告: 保存播放列表失败: %v", err, err)
	}

	if !wasPlayingRemoved {
		return
	}

	if len(p.app.Playlist) == 0 {
		p.app.stopPlaybackAndClear()
		return
	}

	nextIndex := keptBefore
	if nextIndex >= len(p.app.Playlist) {
		nextIndex = len(p.app.Playlist) - 1
	}
	p.lastRemoveTime = time.Now()
	p.app.PlaySongWithSwitchAndRender(p.app.Playlist[nextIndex], false, false)
}

// HandleSignal handles window resize events.
//
// HandleSignal 处理窗口大小调整事件。
func (p *Library) HandleSignal(sig os.Signal) error {
	if sig == syscall.SIGWINCH {
		p.View()
	}
	return nil
}

// View renders the library page based on the current mode.
//
// View 根据当前模式渲染媒体库页面。
func (p *Library) View() {
	p.app.beginFrame()
	defer p.app.endFrame()
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		w, h = 80, 24
	}

	var buf strings.Builder
	if !p.app.diffRender {
		buf.WriteString("\x1b[2J\x1b[3J\x1b[H")
	}

	title := "Library"
	titleX := (w - len(title)) / 2
	fmt.Fprintf(&buf, "\x1b[1;1H\x1b[K\x1b[1;%dH\x1b[1m%s\x1b[0m", titleX, title)
	buf.WriteString("\x1b[2;1H\x1b[K")

	listHeight := h - 4

	if w < 20 || h < 8 {
		for row := 2; row <= h; row++ {
			fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[K", row)
		}
		msg := "Terminal too small to browse"
		if GlobalConfig.App.HelpLanguage == "zh" {
			msg = "终端过小，无法浏览媒体库"
		}
		msg = truncateToWidthFromStart(msg, max(w-1, 1))
		x := max((w-displayWidth(msg))/2, 0) + 1
		fmt.Fprintf(&buf, "\x1b[%d;%dH\x1b[90m%s\x1b[0m", max(h/2, 1), x, msg)
		fmt.Print(buf.String())
		return
	}

	isSearchView := p.searchQuery != ""

	var currentListLength int
	if isSearchView {
		currentListLength = len(p.filteredSongPaths)
	} else {
		currentListLength = len(p.entries)
	}

	var currentCursor int
	var currentOffset int
	if isSearchView {
		currentCursor = p.searchCursor
		currentOffset = p.searchOffset
	} else {
		currentCursor = p.cursor
		currentOffset = p.offset
	}

	effectiveHeight := listHeight
	hasSepRows := isSearchView && p.searchDirCount > 0 && p.searchDirCount < len(p.filteredSongPaths)
	if p.coverCards() {
		effectiveHeight = listHeight / 3
		if hasSepRows {
			effectiveHeight = (listHeight - 1) / 3
		}
	} else if hasSepRows {
		effectiveHeight--
	}
	if currentCursor < currentOffset {
		currentOffset = currentCursor
	}
	if currentCursor >= currentOffset+effectiveHeight {
		currentOffset = currentCursor - effectiveHeight + 1
	}

	if isSearchView {
		p.searchOffset = currentOffset
	} else {
		p.offset = currentOffset
	}

	if p.isSearching || p.searchQuery != "" {
		footer := fmt.Sprintf("Search: %s", p.searchQuery)
		if p.nameDisplayHint.showing() {
			footer = "Name: " + nameDisplayModeName(p.nameDisplayMode)
		}
		buf.WriteString(p.drawSearchFooter(w, h, footer))
	} else {
		footer := fmt.Sprintf("Path: %s", p.rootDisplayPath())
		if p.nameDisplayHint.showing() {
			footer = "Name: " + nameDisplayModeName(p.nameDisplayMode)
		} else if p.sortModeHint.showing() {
			footer = "Sort: " + sortModeName(p.sortMode)
		}
		buf.WriteString(p.drawPathFooter(w, h, footer))
	}

	buf.WriteString(p.renderColumns(w, listHeight))

	fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[K", h-1)

	buf.WriteString(p.drawScrollbar(listHeight, effectiveHeight, currentListLength, currentOffset))
	fmt.Print(buf.String())
}

// rootDisplayPath returns the current path shown relative to the music library
// root, using the user's music folder name as the root node, e.g. "music/JENNIE".
//
// rootDisplayPath 返回以用户音乐文件夹名作为根节点的当前路径显示文本，
// 例如 "music/JENNIE"。
func (p *Library) rootDisplayPath() string {
	root := filepath.Base(filepath.Clean(p.initialPath))
	if root == "." || root == string(filepath.Separator) {
		root = filepath.Clean(p.initialPath)
	}
	rel, err := filepath.Rel(p.initialPath, p.currentPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return root
	}
	return filepath.Join(root, rel)
}

// drawSearchFooter is a helper for drawing the search footer with cursor positioning.
//
// drawSearchFooter 是一个用于绘制带有光标定位的搜索页脚的辅助函数。
func (p *Library) drawSearchFooter(w, h int, footerText string) string {
	footerText = truncateToWidth(footerText, w)
	footerX := max((w-len(footerText))/2, 1)
	out := fmt.Sprintf("\x1b[%d;1H\x1b[K\x1b[%d;%dH\x1b[37m%s\x1b[0m", h, h, footerX, footerText)
	if p.isSearching {
		runes := []rune(p.searchQuery)
		pos := min(p.searchInputPos, len(runes))
		cursorX := footerX + displayWidth("Search: "+string(runes[:pos]))
		if cursorX <= w {
			out += fmt.Sprintf("\x1b[%d;%dH█", h, cursorX)
		}
	}
	return out
}

// drawPathFooter is a helper for drawing the path footer.
//
// drawPathFooter 是一个用于绘制路径页脚的辅助函数。
func (p *Library) drawPathFooter(w, h int, footerText string) string {
	footerText = truncateToWidth(footerText, w)
	footerX := max((w-len(footerText))/2, 1)
	return fmt.Sprintf("\x1b[%d;1H\x1b[K\x1b[%d;%dH\x1b[37m%s\x1b[0m", h, h, footerX, footerText)
}

// truncateToWidth shortens text with a leading ellipsis so that its display
// width fits within the given width.
//
// truncateToWidth 以省略号开头对文本进行截断，使其显示宽度不超过给定宽度。
func truncateToWidth(text string, w int) string {
	if w <= 3 {
		return ""
	}
	if displayWidth(text) <= w {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 && displayWidth("..."+string(runes)) > w {
		runes = runes[1:]
	}
	return "..." + string(runes)
}

// truncateToWidthFromStart shortens text with a trailing ellipsis so that its
// display width fits within the given width.
//
// truncateToWidthFromStart 以结尾省略号对文本进行截断，使其显示宽度不超过给定宽度。
func truncateToWidthFromStart(text string, w int) string {
	if w <= 3 {
		return ""
	}
	if displayWidth(text) <= w {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 && displayWidth(string(runes)+"...") > w {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "..."
}

// getDirEntryLine generates the display row and style for a directory entry.
//
// getDirEntryLine 为目录条目生成显示行和样式。
func (p *Library) getDirEntryLine(libEntry LibraryEntry, fullPath string, isCursor bool) (rowText, string) {
	style := "\x1b[0m"
	isLink := libEntry.info.Mode()&os.ModeSymlink != 0
	row := rowText{}
	if !libEntry.isDir {
		row.first, row.second, row.aligned = nameDisplayRow(libEntry.entry.Name(), p.nameDisplayMode)
	} else {
		row.first = libEntry.entry.Name()
	}

	if isLink {
		if row.aligned {
			row.second += "@"
		} else {
			row.first += "@"
		}
	}

	if libEntry.isDir {
		isDirPartiallySelected := false
		if cached, ok := p.dirSelectionCache[fullPath]; ok {
			isDirPartiallySelected = cached
		} else {
			isDirPartiallySelected = p.dirHasSelection(fullPath)
			p.dirSelectionCache[fullPath] = isDirPartiallySelected
		}
		row.first += "/"
		if isDirPartiallySelected {
			row.prefix = "✓ "
			style += "\x1b[32m"
		} else {
			row.prefix = "▸ "
		}
	} else {
		if p.selected[fullPath] {
			row.prefix = "✓ "
			style += "\x1b[32m"
		} else {
			row.prefix = "  "
		}
	}
	if isCursor {
		style += "\x1b[7m"
	}
	return row, style
}

// drawScrollbar draws a scrollbar on the right side of the screen. visibleItems
// is the number of list items one screen shows, which differs from the screen
// rows in the cover card mode.
//
// drawScrollbar 在屏幕右侧绘制一个滚动条。visibleItems 是一屏显示的列表项数，
// 封面卡片模式下与屏幕行数不同。
func (p *Library) drawScrollbar(listHeight, visibleItems, totalItems, currentOffset int) string {
	w, _, _ := term.GetSize(int(os.Stdout.Fd()))

	thumbSize := 0
	thumbStart := 0
	if totalItems > visibleItems {
		thumbSize = max(listHeight*visibleItems/totalItems, 1)
		scrollRange := totalItems - visibleItems
		thumbRange := listHeight - thumbSize
		if scrollRange > 0 {
			thumbStart = currentOffset * thumbRange / scrollRange
		}
	}

	var buf strings.Builder
	for i := range listHeight {
		cell := "│"
		if totalItems <= visibleItems {
			cell = " "
		} else if i >= thumbStart && i < thumbStart+thumbSize {
			cell = "┃"
		}
		fmt.Fprintf(&buf, "\x1b[%d;%dH%s", i+3, w, cell)
	}
	return buf.String()
}

// Tick for Library does nothing, as it's event-driven.
//
// Library的Tick方法不执行任何操作，因为它是事件驱动的。
// Tick counts down the sort mode footer and restores the path display when
// the countdown ends.
//
// Tick 递减排序方式页脚的倒计时，倒计时结束时恢复路径显示。
func (p *Library) Tick() {
	nameEnded := p.nameDisplayHint.ended()
	sortEnded := p.sortModeHint.ended()
	if nameEnded || sortEnded {
		p.View()
	}
}

// isAudioFile checks if a file has a supported audio extension.
//
// isAudioFile 检查文件是否具有支持的音频扩展名。
func isAudioFile(filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return ext == ".flac" || ext == ".mp3" || ext == ".wav" || ext == ".ogg"
}

// dirExists reports whether the path is an existing directory.
//
// dirExists 判断路径是否为存在的目录。
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// entryNameAt returns the entry name at the index, or an empty string when the
// index is out of range.
//
// entryNameAt 返回索引处的条目名；索引越界时返回空字符串。
func entryNameAt(entries []LibraryEntry, index int) string {
	if index >= 0 && index < len(entries) {
		return entries[index].entry.Name()
	}
	return ""
}

// indexOfEntryName returns the position of the named entry. When the name is
// empty or the entry is gone, it falls back to the fallback index clamped
// into range.
//
// indexOfEntryName 返回命名条目的位置。名字为空或条目消失时，
// 回退到钳制在范围内的 fallback 索引。
func indexOfEntryName(entries []LibraryEntry, name string, fallback int) int {
	if name != "" {
		for i, entry := range entries {
			if entry.entry.Name() == name {
				return i
			}
		}
	}
	if fallback >= len(entries) {
		fallback = len(entries) - 1
	}
	if fallback < 0 {
		fallback = 0
	}
	return fallback
}

// entriesEqual reports whether two listings hold the same entries in the same
// order.
//
// entriesEqual 判断两个列表是否按相同顺序包含相同条目。
func entriesEqual(a, b []LibraryEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].isDir != b[i].isDir || a[i].entry.Name() != b[i].entry.Name() {
			return false
		}
	}
	return true
}

// filterExistingPaths keeps only the paths that still exist on disk.
//
// filterExistingPaths 只保留磁盘上仍存在的路径。
func filterExistingPaths(paths []string) []string {
	kept := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			kept = append(kept, path)
		}
	}
	return kept
}
