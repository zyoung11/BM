package main

import (
	"bufio"
	"fmt"
	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/speaker"
	"golang.org/x/term"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// minLibraryRefreshMs is the hard floor for the configured library refresh
// intervals. Configured values between 1 and 49 milliseconds are raised to it.
//
// minLibraryRefreshMs 是配置的媒体库刷新间隔的硬下限。
// 1 至 49 毫秒之间的配置值提升为该下限。
const minLibraryRefreshMs = 50

// songExistsInPlaylist checks if a song exists in the current playlist.
//
// songExistsInPlaylist 检查歌曲是否存在于当前播放列表中。
func songExistsInPlaylist(songPath string, playlist []string) bool {
	return slices.Contains(playlist, songPath)
}

// Key constants for special keys.
//
// 特殊按键的常量定义。
const (
	KeyArrowUp = 1000 + iota
	KeyArrowDown
	KeyArrowLeft
	KeyArrowRight
	KeyEnter
	KeyBackspace
	KeyDelete
	KeyHome
	KeyEnd
)

// consumeCSISequence reads and discards a CSI (Control Sequence Introducer) escape
// sequence from the terminal. CSI sequences start with ESC [ followed by parameter
// bytes (0x30-0x3F), intermediate bytes (0x20-0x2F), and a final byte (0x40-0x7E).
// Only arrow key sequences (ending in A/B/C/D) are forwarded; all other CSI
// sequences are silently discarded to prevent ESC from leaking as a quit signal.
//
// consumeCSISequence 从终端读取并丢弃一个CSI（控制序列引导符）转义序列。
// CSI序列以 ESC [ 开头，后跟参数字节（0x30-0x3F）、中间字节（0x20-0x2F）和终止字节（0x40-0x7E）。
// 只有箭头键序列（以A/B/C/D结尾）会被转发；所有其他CSI序列会被静默丢弃，
// 以防止ESC泄露为退出信号。
func consumeCSISequence(keys chan rune, keyCh chan<- rune) {
	var param strings.Builder
	for {
		select {
		case b := <-keys:
			if b >= '0' && b <= '9' {
				param.WriteString(string(b))
				continue
			}
			if b >= 0x40 && b <= 0x7E {
				switch {
				case b == 'A':
					keyCh <- KeyArrowUp
				case b == 'B':
					keyCh <- KeyArrowDown
				case b == 'C':
					keyCh <- KeyArrowRight
				case b == 'D':
					keyCh <- KeyArrowLeft
				case b == '~' && param.String() == "3":
					keyCh <- KeyDelete
				case b == 'H' || (b == '~' && (param.String() == "1" || param.String() == "7")):
					keyCh <- KeyHome
				case b == 'F' || (b == '~' && (param.String() == "4" || param.String() == "8")):
					keyCh <- KeyEnd
				}
				return
			}
		case <-time.After(25 * time.Millisecond):
			return
		}
	}
}

// App represents the main TUI application and holds shared state.
//
// App 代表主TUI应用程序并持有共享状态。
type App struct {
	player           *audioPlayer
	mprisServer      *MPRISServer
	pages            []Page
	currentPageIndex int

	// helpOpen marks that the full-screen keyboard shortcuts help is shown.
	//
	// helpOpen 表示全屏快捷键帮助页正在显示。
	helpOpen bool
	// confirmQuitOpen marks that the quit confirmation prompt is shown.
	//
	// confirmQuitOpen 表示退出确认提示正在显示。
	confirmQuitOpen bool
	// frameDepth tracks nested atomic screen updates.
	//
	// frameDepth 跟踪原子屏幕更新的嵌套深度。
	frameDepth int
	// diffRender enables differential list rendering without full-screen clears
	// inside terminal multiplexers.
	//
	// diffRender 在终端复用器内启用无全屏清除的差分列表渲染。
	diffRender bool

	// Playlist is owned by the main thread; the only writer is setPlaylist,
	// which republishes derived metadata for cross-goroutine readers (MPRIS).
	// Other goroutines must use PlaylistLen, never this field.
	//
	// Playlist 由主线程独占；唯一写入方是 setPlaylist，它同时为跨 goroutine
	// 读取方（MPRIS）重新发布派生元数据。其他 goroutine 必须使用 PlaylistLen，
	// 不得直接读取本字段。
	Playlist        []string
	playlistMu      sync.Mutex
	playlistLen     atomic.Int64
	LibraryPath     string        // Root path of the music library. / 音乐库的根路径。
	currentSongPath string        // Path of the currently playing song. / 当前播放歌曲的路径。
	playMode        int           // Play mode: 0=repeat one, 1=repeat all, 2=random. / 播放模式: 0=单曲循环, 1=列表循环, 2=随机播放。
	volume          float64       // Saved volume setting. / 保存的音量设置。
	linearVolume    float64       // 0.0 to 1.0 linear volume for display. / 用于显示的线性音量（0.0到1.0）。
	playbackRate    float64       // Saved playback rate setting. / 保存的播放速度设置。
	actionQueue     chan func()   // Action queue for thread-safe UI updates. / 用于线程安全UI更新的操作队列。
	quitChan        chan struct{} // Closed to request a graceful exit from Run. / 关闭以请求 Run 优雅退出。
	sampleRate      beep.SampleRate

	// pollTimer paces the library auto-refresh passes. Its interval is the
	// configured library refresh time and depends on whether the library
	// page is visible.
	//
	// pollTimer 控制媒体库自动刷新的节奏。间隔取配置的媒体库刷新时间，
	// 并取决于媒体库页面是否可见。
	pollTimer *time.Timer

	// Play history. / 播放历史记录。
	playHistory         []string // Stores up to 100 played songs. / 存储最多100首播放过的歌曲。
	historyIndex        int      // Current position in the play history. / 在播放历史中的当前位置。
	isNavigatingHistory bool     // True if navigating through history. / 如果正在历史记录中导航，则为true。

	// Corrupted file tracking. / 损坏文件跟踪。
	corruptedFiles map[string]bool // Records corrupted FLAC files. / 记录损坏的FLAC文件。

	// Random mode transition tracking. / 随机模式切换跟踪。
	switchedToRandom bool // True if just switched to random mode and haven't played yet. / 如果刚切换到随机模式且尚未播放。

	// Auto-advance (gapless) state: background-decoded next song, either
	// queued into the gapless queue (same rate) or held for the advance path
	// (rate change).
	//
	// 自动推进（gapless）状态：后台解码的下一首，采样率相同时排入无缝队列，
	// 需要变更采样率时暂存给推进路径。
	pendingMu        sync.Mutex
	pendingDecoder   beep.StreamSeekCloser
	pendingPath      string
	pendingFormat    beep.Format
	pendingPreparing bool
	pendingToken     uint64
	advancing        atomic.Bool

	// notificationsEnabled mirrors enable_notifications at startup and can be
	// toggled at runtime with the player key; it is never written back to
	// the config.
	//
	// notificationsEnabled 启动时镜像 enable_notifications，可在运行时用
	// 播放器按键切换；不会写回配置文件。
	notificationsEnabled bool

	// coverCards caches rendered cover art for the cover card name display
	// mode, shared by the playlist and the library.
	//
	// coverCards 缓存封面卡片显示模式的已渲染封面，播放列表与媒体库共用。
	coverCards         map[coverCardKey]coverCard
	coverPending       map[coverCardKey]bool
	coverMu            sync.Mutex
	coverSem           chan struct{}
	coverRedrawPending atomic.Bool

	// forcedTextMode is set at startup when running inside a terminal
	// multiplexer (tmux, zellij, GNU screen, byobu), where image protocols
	// cannot be relied upon; the player then renders text-only and layout
	// switching is disabled.
	//
	// forcedTextMode 在终端复用器（tmux、zellij、GNU screen、byobu）内运行时
	// 于启动时设置——这类环境里图像协议不可依赖，播放器随即只渲染纯文本，
	// 并禁用布局切换。
	forcedTextMode bool
}

// Page defines the interface for a TUI page.
//
// Page 定义了TUI页面的接口。
type Page interface {
	Init()
	HandleKey(key rune) (Page, bool, error)
	HandleSignal(sig os.Signal) error
	View()
	Tick()
}

// Transient on-screen hints stay visible for a fixed wall-clock duration. The
// durations are independent of the UI tick interval, so changing that interval
// no longer changes how long a hint stays up.
const (
	volumeHintDuration = 5 * time.Second
	rateHintDuration   = 5 * time.Second

	notificationHintDuration = 5 * time.Second
	layoutIndicatorDuration  = time.Second

	sortModeHintDuration = 5 * time.Second
	nameDisplayDuration  = 5 * time.Second
)

// hintDeadline is the wall-clock expiry of one transient on-screen hint. It
// stores an absolute deadline instead of a tick count, so the hint keeps
// running while its page is not the current one and switching pages never
// freezes it on screen.
type hintDeadline struct {
	until time.Time
}

// start restarts the hint for the given duration.
func (h *hintDeadline) start(d time.Duration) {
	h.until = time.Now().Add(d)
}

// stop ends the hint at once.
func (h *hintDeadline) stop() {
	h.until = time.Time{}
}

// showing reports whether the hint is on screen right now. An expired deadline
// simply answers false, so a stale value never reaches the screen.
func (h *hintDeadline) showing() bool {
	return !h.until.IsZero() && time.Now().Before(h.until)
}

// ended reports whether a hint that was running has now run out, clearing the
// deadline so the transition is reported exactly once. A page calls this from
// its tick to repaint the moment a hint disappears, which showing cannot
// signal on its own because it also answers false for a hint that never ran.
func (h *hintDeadline) ended() bool {
	if h.until.IsZero() || time.Now().Before(h.until) {
		return false
	}
	h.until = time.Time{}
	return true
}

// switchToPage switches the application to the page at the given index.
//
// switchToPage 将应用程序切换到给定索引的页面。
func (a *App) switchToPage(index int) {
	if index >= 0 && index < len(a.pages) && index != a.currentPageIndex {
		a.currentPageIndex = index
		if GlobalConfig.App.DefaultPage == 3 {
			if err := SavePage(index); err != nil {
				l.Warnf("failed to save page: %v\n\n警告: 保存页面失败: %v", err, err)
			}
		}
		newPage := a.pages[a.currentPageIndex]
		a.beginFrame()
		fmt.Print("\x1b[2J\x1b[3J\x1b[H") // Clear screen completely
		newPage.Init()
		newPage.View()
		a.endFrame()
		a.resetPollTimer()
	}
}

// stopCurrentPlayback drains and closes the current playback chain. Setting
// Ctrl.Streamer to nil makes the mixer drop the chain on its next pull, and
// closing the decoder releases its file handle.
//
// stopCurrentPlayback 排干并关闭当前播放链。将 Ctrl.Streamer 置 nil 会让混音器
// 在下一次拉取时移除该链，关闭解码器则释放其文件句柄。
func (a *App) stopCurrentPlayback() {
	if a.player == nil {
		return
	}
	speaker.Lock()
	a.player.ctrl.Streamer = nil
	a.player.ctrl.Paused = true
	streamer := a.player.streamer
	var pending *queuedSong
	if a.player.queue != nil {
		pending = a.player.queue.takeNext()
	}
	speaker.Unlock()
	if streamer != nil {
		streamer.Close()
	}
	if pending != nil {
		pending.decoder.Close()
	}
}

// stopPlaybackAndClear stops playback and resets the playback state to empty:
// the chain is drained and closed, any prepared next song is dropped, the
// player is cleared, and MPRIS and the player page are updated.
//
// stopPlaybackAndClear 停止播放并把播放状态重置为空：排干并关闭播放链、
// 丢弃已准备的下一首、清空 player，并同步 MPRIS 与播放器页面。
func (a *App) stopPlaybackAndClear() {
	a.stopCurrentPlayback()
	a.invalidatePendingNext()
	a.player = nil
	a.setCurrentSong("")
	if a.mprisServer != nil {
		a.mprisServer.StopService()
		a.mprisServer = nil
	}
	if len(a.pages) > 0 {
		if playerPage, ok := a.pages[0].(*PlayerPage); ok {
			playerPage.UpdateSong("")
		}
	}
}

// setPlaylist replaces the playlist and republishes its length for
// cross-goroutine readers. It is the only allowed writer of App.Playlist.
// Every change drops any prepared next song, so a queued pick never outlives
// the list it was drawn from. When CanGoNext/CanGoPrevious flip, a
// PropertiesChanged signal is emitted.
//
// setPlaylist 替换播放列表并为跨 goroutine 读取方重新发布长度。它是
// App.Playlist 唯一允许的写入方。每次变更都会丢弃已准备的下一首，
// 保证排入的歌曲始终来自当前歌单。CanGoNext/CanGoPrevious 翻转时发送
// PropertiesChanged 信号。
func (a *App) setPlaylist(pl []string) {
	a.playlistMu.Lock()
	a.Playlist = pl
	a.playlistMu.Unlock()
	old := a.playlistLen.Load()
	a.playlistLen.Store(int64(len(pl)))
	a.invalidatePendingNext()
	if a.mprisServer != nil && (old > 1) != (int64(len(pl)) > 1) {
		a.mprisServer.UpdateProperties()
	}
}

// playlistContains reports whether one song is in the playlist. It is safe to
// call from background workers.
//
// playlistContains 报告一首歌是否在播放列表中。可从后台协程安全调用。
func (a *App) playlistContains(songPath string) bool {
	a.playlistMu.Lock()
	defer a.playlistMu.Unlock()
	return slices.Contains(a.Playlist, songPath)
}

// PlaylistLen returns the current playlist length. Safe to call from any
// goroutine; the value is published by the main thread on every mutation.
//
// PlaylistLen 返回当前播放列表长度。可从任意 goroutine 安全调用；
// 该值由主线程在每次变更时发布。
func (a *App) PlaylistLen() int {
	return int(a.playlistLen.Load())
}

// libraryPage returns the library page wherever it sits in the page list.
//
// libraryPage 返回媒体库页面，无论它在页面列表中的哪个位置。
func (a *App) libraryPage() (*Library, bool) {
	for _, page := range a.pages {
		if library, ok := page.(*Library); ok {
			return library, true
		}
	}
	return nil, false
}

// playlistPage returns the PlayList page when it is registered.
//
// playlistPage 返回已注册的播放列表页面。
func (a *App) playlistPage() (*PlayList, bool) {
	for _, page := range a.pages {
		if playlist, ok := page.(*PlayList); ok {
			return playlist, true
		}
	}
	return nil, false
}

// refreshCurrentView redraws the current page after background data changed,
// unless an overlay owns the screen.
//
// refreshCurrentView 在后台数据变化后重绘当前页面；覆盖层占用屏幕时跳过。
func (a *App) refreshCurrentView() {
	if a.overlayOpen() {
		return
	}
	a.pages[a.currentPageIndex].View()
}

// libraryPollDelay returns the delay until the next library auto-refresh
// pass: the foreground interval on the library page and the background
// interval elsewhere. A non-positive interval disables the pass.
//
// libraryPollDelay 返回距下一次媒体库自动刷新的等待时间：媒体库页面用前台间隔，
// 其他页面用后台间隔。间隔取非正数时禁用该刷新。
func (a *App) libraryPollDelay() time.Duration {
	ms := GlobalConfig.App.LibraryRefreshBgMs
	if _, ok := a.pages[a.currentPageIndex].(*Library); ok {
		ms = GlobalConfig.App.LibraryRefreshMs
	}
	if ms <= 0 {
		return 0
	}
	if ms < minLibraryRefreshMs {
		ms = minLibraryRefreshMs
	}
	return time.Duration(ms) * time.Millisecond
}

// resetPollTimer rearms the library auto-refresh timer with the interval that
// matches the current page. A disabled interval leaves the timer stopped.
//
// resetPollTimer 按当前页面对应的间隔重新武装媒体库自动刷新定时器。
// 间隔被禁用时定时器保持停止。
func (a *App) resetPollTimer() {
	if a.pollTimer == nil {
		return
	}
	a.pollTimer.Stop()
	if delay := a.libraryPollDelay(); delay > 0 {
		a.pollTimer.Reset(delay)
	}
}

// pollLibrary runs one auto-refresh pass: it drops playlist and history
// entries whose files vanished, re-reads the visible library listings and
// schedules a background rebuild of the search cache.
//
// pollLibrary 执行一次自动刷新：清除文件已消失的播放列表和播放历史条目，
// 重读媒体库可见列表，并调度搜索缓存的后台重建。
func (a *App) pollLibrary() {
	changed := a.cleanupMissingPlaylistEntries()
	if library, ok := a.pages[a.currentPageIndex].(*Library); ok {
		if library.refreshBrowsing() {
			changed = true
		}
	}
	if library, ok := a.libraryPage(); ok {
		library.scheduleGlobalCacheRefresh()
	}
	if changed {
		a.refreshCurrentView()
	}
}

// cleanupMissingPlaylistEntries removes playlist and history entries whose
// files no longer exist on disk. When the playing song vanished, playback
// switches to the next surviving song.
//
// cleanupMissingPlaylistEntries 清除播放列表和播放历史中文件已不存在的条目。
// 正在播放的歌曲消失时，播放切换到下一首仍存在的歌曲。
func (a *App) cleanupMissingPlaylistEntries() bool {
	missing := make(map[string]bool)
	for _, songPath := range a.Playlist {
		if _, err := os.Stat(songPath); err != nil && os.IsNotExist(err) {
			missing[songPath] = true
		}
	}
	if len(missing) == 0 {
		return false
	}

	playingPath := a.playingSongPath()
	playingIndex := -1
	for i, songPath := range a.Playlist {
		if songPath == playingPath {
			playingIndex = i
			break
		}
	}
	wasPlayingRemoved := playingIndex >= 0 && missing[playingPath]

	keptBefore := 0
	newPlaylist := make([]string, 0, len(a.Playlist))
	for i, songPath := range a.Playlist {
		if missing[songPath] {
			continue
		}
		if playingIndex >= 0 && i < playingIndex {
			keptBefore++
		}
		newPlaylist = append(newPlaylist, songPath)
	}

	a.setPlaylist(newPlaylist)
	for songPath := range missing {
		a.removeFromPlayHistory(songPath)
	}
	if err := SavePlaylist(a.Playlist, a.LibraryPath); err != nil {
		l.Warnf("failed to save playlist: %v\n\n警告: 保存播放列表失败: %v", err, err)
	}

	if !wasPlayingRemoved {
		return true
	}
	if len(a.Playlist) == 0 {
		a.stopPlaybackAndClear()
		return true
	}
	nextIndex := keptBefore
	if nextIndex >= len(a.Playlist) {
		nextIndex = len(a.Playlist) - 1
	}
	a.PlaySongWithSwitchAndRender(a.Playlist[nextIndex], false, false)
	return true
}

// Quit requests a graceful exit of the Run loop. Safe to call from any
// goroutine (e.g. the D-Bus MPRIS handler).
//
// Quit 请求 Run 循环优雅退出。可从任意 goroutine 调用（例如 D-Bus MPRIS 处理器）。
func (a *App) Quit() {
	a.actionQueue <- func() {
		select {
		case <-a.quitChan:
		default:
			close(a.quitChan)
		}
	}
}

// inTerminalMultiplexer reports whether the process runs inside a terminal
// multiplexer (tmux, zellij, GNU screen, byobu), where image protocols cannot
// be relied upon and the UI falls back to text-only display.
//
// inTerminalMultiplexer 报告进程是否运行在终端复用器（tmux、zellij、
// GNU screen、byobu）内——这类环境里图像协议不可依赖，界面回退为纯文本显示。
func inTerminalMultiplexer() bool {
	if os.Getenv("TMUX") != "" || os.Getenv("ZELLIJ") != "" || os.Getenv("STY") != "" {
		return true
	}
	term := strings.ToLower(os.Getenv("TERM"))
	return strings.HasPrefix(term, "tmux") || strings.HasPrefix(term, "screen")
}

// PlaySong plays the specified song file.
//
// PlaySong 播放指定的歌曲文件。
func (a *App) PlaySong(songPath string) error {
	return a.PlaySongWithSwitch(songPath, true)
}

// PlaySongWithSwitch plays the specified song file, with an option to switch to the player page.
//
// PlaySongWithSwitch 播放指定的歌曲文件，并可选择是否跳转到播放页面。
func (a *App) PlaySongWithSwitch(songPath string, switchToPlayer bool) error {
	return a.PlaySongWithSwitchAndRender(songPath, switchToPlayer, true)
}

// PlaySongWithSwitchAndRender plays the specified song file, with options to switch to the player page and force a re-render.
//
// PlaySongWithSwitchAndRender 播放指定的歌曲文件，并可选择是否跳转到播放页面和是否强制重新渲染。
func (a *App) PlaySongWithSwitchAndRender(songPath string, switchToPlayer bool, forceRender bool) error {
	// Do nothing if it's the same song.
	// 如果是同一首歌，则不执行任何操作。
	if a.currentSongPath == songPath && a.player != nil {
		if switchToPlayer {
			a.switchToPage(0) // PlayerPage
		}
		return nil
	}

	// Stop current playback.
	// 停止当前播放。
	a.stopCurrentPlayback()
	a.invalidatePendingNext()

	streamer, format, err := decodeAudioFile(songPath)
	if err != nil {
		a.MarkFileAsCorrupted(songPath)
		return fmt.Errorf("Failed to decode audio: %v\n\n解码音频失败: %v", err, err)
	}

	var playerPage *PlayerPage
	if page, ok := a.pages[0].(*PlayerPage); ok {
		playerPage = page
	}

	if a.sampleRate != format.SampleRate {
		if err := speaker.ReInit(format.SampleRate, format.SampleRate.N(time.Second/30)); err != nil {
			streamer.Close()
			return fmt.Errorf("Failed to reinit speaker: %v\n\n重新初始化扬声器失败: %v", err, err)
		}
		a.sampleRate = format.SampleRate
	}

	audioStream := streamer

	player, err := newAudioPlayer(audioStream, format, a.volume, a.playbackRate, songPath, a.playMode == 0)
	if err != nil {
		streamer.Close()
		return fmt.Errorf("Failed to create player: %v\n\n创建播放器失败: %v", err, err)
	}

	if player.queue != nil {
		a.armQueueExhaust(player.queue)
	}

	speaker.Lock()
	a.player = player
	a.currentSongPath = songPath
	speaker.Unlock()

	speaker.Play(a.player.volume)

	a.addToPlayHistory(songPath)

	if a.mprisServer != nil {
		a.mprisServer.StopService()
	}
	mprisServer, err := NewMPRISServer(a, player, songPath)
	if err == nil {
		if err := mprisServer.Start(); err == nil {
			mprisServer.StartUpdateLoop()
			mprisServer.UpdatePlaybackStatus(true)
			mprisServer.UpdateMetadata()
		}
	}
	speaker.Lock()
	a.mprisServer = mprisServer
	speaker.Unlock()

	if switchToPlayer {
		a.currentPageIndex = 0 // Directly set the page index
		playerPage.UpdateSong(songPath)

		if forceRender {
			// This is for song changes during runtime.
			// Clear the screen and redraw the page.
			a.beginFrame()
			fmt.Print("\x1b[2J\x1b[3J\x1b[H")
			playerPage.Init()
			playerPage.View()
			a.endFrame()
		}
		// If forceRender is false (autostart), do nothing more.
		// The initial render is handled by app.Run().
	} else {
		// When not switching to player page, just update the song path without rendering
		playerPage.UpdateSong(songPath)
	}

	return nil
}

// addToPlayHistory adds a song to the play history.
// Only records in random mode (playMode == 2).
// Ensures uniqueness: if the song already exists, removes the old entry first.
//
// addToPlayHistory 添加歌曲到播放历史记录。
// 仅在随机模式（playMode == 2）下记录。
// 确保唯一性：如果歌曲已存在，先删除旧记录。
func (a *App) addToPlayHistory(songPath string) {
	if a.playMode != 2 {
		a.isNavigatingHistory = false
		if err := SaveCurrentSong(songPath, a.LibraryPath); err != nil {
			l.Warnf("failed to save current song: %v\n\n警告: 保存当前歌曲失败: %v", err, err)
		}
		return
	}

	for i, song := range a.playHistory {
		if song == songPath {
			a.playHistory = append(a.playHistory[:i], a.playHistory[i+1:]...)
			if i < a.historyIndex {
				a.historyIndex--
			} else if i == a.historyIndex {
				a.historyIndex = len(a.playHistory) - 1
			}
			break
		}
	}

	if a.historyIndex < len(a.playHistory)-1 {
		a.playHistory = a.playHistory[:a.historyIndex+1]
	}

	a.playHistory = append(a.playHistory, songPath)

	effectiveSize := a.getEffectiveHistorySize()
	if len(a.playHistory) > effectiveSize {
		a.playHistory = a.playHistory[1:]
	}

	a.historyIndex = len(a.playHistory) - 1
	a.isNavigatingHistory = false

	// Save both play history and current song
	if err := SavePlayHistory(a.playHistory, a.LibraryPath); err != nil {
		l.Warnf("failed to save play history: %v\n\n警告: 保存播放历史失败: %v", err, err)
	}
	if err := SaveCurrentSong(songPath, a.LibraryPath); err != nil {
		l.Warnf("failed to save current song: %v\n\n警告: 保存当前歌曲失败: %v", err, err)
	}
}

// removeFromPlayHistory removes all occurrences of a song from the play history.
//
// removeFromPlayHistory 从播放历史中删除指定歌曲的所有记录。
func (a *App) removeFromPlayHistory(songPath string) {
	newHistory := make([]string, 0, len(a.playHistory))
	newIndex := a.historyIndex
	removedBefore := 0

	for i, song := range a.playHistory {
		if song == songPath {
			if i < a.historyIndex {
				removedBefore++
			}
			continue
		}
		newHistory = append(newHistory, song)
	}

	if removedBefore > 0 {
		newIndex = max(a.historyIndex-removedBefore, 0)
	}
	if newIndex >= len(newHistory) {
		newIndex = len(newHistory) - 1
	}

	a.playHistory = newHistory
	a.historyIndex = newIndex

	if err := SavePlayHistory(a.playHistory, a.LibraryPath); err != nil {
		l.Warnf("failed to save play history: %v\n\n警告: 保存播放历史失败: %v", err, err)
	}
}

// recordCurrentSongToHistory records the current song to play history.
// Used when switching to random mode or exiting while in random mode.
//
// recordCurrentSongToHistory 记录当前歌曲到播放历史。
// 用于切换到随机模式或在随机模式下退出时。
func (a *App) recordCurrentSongToHistory() {
	if a.currentSongPath == "" {
		return
	}

	// Remove existing entry if present
	for i, song := range a.playHistory {
		if song == a.currentSongPath {
			a.playHistory = append(a.playHistory[:i], a.playHistory[i+1:]...)
			if i < a.historyIndex {
				a.historyIndex--
			} else if i == a.historyIndex {
				a.historyIndex = len(a.playHistory) - 1
			}
			break
		}
	}

	a.playHistory = append(a.playHistory, a.currentSongPath)

	effectiveSize := a.getEffectiveHistorySize()
	if len(a.playHistory) > effectiveSize {
		a.playHistory = a.playHistory[1:]
	}

	a.historyIndex = len(a.playHistory) - 1

	if err := SavePlayHistory(a.playHistory, a.LibraryPath); err != nil {
		l.Warnf("failed to save play history: %v\n\n警告: 保存播放历史失败: %v", err, err)
	}
}

// getEffectiveHistorySize returns the effective history size limit.
// It is the minimum of MaxHistorySize and the playlist length.
//
// getEffectiveHistorySize 返回有效的历史记录大小限制。
// 它是 MaxHistorySize 和播放列表长度的最小值。
func (a *App) getEffectiveHistorySize() int {
	playlistLen := len(a.Playlist)
	if playlistLen == 0 {
		return GlobalConfig.App.MaxHistorySize
	}
	if playlistLen < GlobalConfig.App.MaxHistorySize {
		return playlistLen
	}
	return GlobalConfig.App.MaxHistorySize
}

// setCurrentSong updates the current song path and saves it to storage.
//
// setCurrentSong 更新当前歌曲路径并保存到存储。
func (a *App) setCurrentSong(songPath string) {
	a.currentSongPath = songPath
	if err := SaveCurrentSong(songPath, a.LibraryPath); err != nil {
		l.Warnf("failed to save current song: %v\n\n警告: 保存当前歌曲失败: %v", err, err)
	}
}

// playingSongPath returns the song the audio chain is actually streaming.
// Right after a seamless queue handoff it leads App.currentSongPath, which
// only catches up on the next UI tick.
//
// playingSongPath 返回音频链实际正在播放的歌曲路径。无缝换源刚发生时它领先于
// App.currentSongPath，后者要到下一个 UI tick 才同步。
func (a *App) playingSongPath() string {
	if a.player != nil && a.player.queue != nil {
		if hp := a.player.queue.path(); hp != "" {
			return hp
		}
	}
	return a.currentSongPath
}

// sanitizePlayHistory cleans up the play history at startup:
// 1. Removes songs not in the playlist
// 2. Removes duplicate entries (keeps the newest)
// 3. Trims history from the oldest if it exceeds the limit
//
// sanitizePlayHistory 在启动时清理播放历史：
// 1. 删除不在播放列表中的歌曲
// 2. 删除重复项（保留最新的）
// 3. 如果超出限制，从最旧的开始删除
func sanitizePlayHistory(history []string, playlist []string) []string {
	if len(history) == 0 {
		return history
	}

	playlistSet := make(map[string]bool, len(playlist))
	for _, song := range playlist {
		playlistSet[song] = true
	}

	seen := make(map[string]bool)
	cleaned := make([]string, 0, len(history))
	for _, song := range slices.Backward(history) {
		if !playlistSet[song] {
			continue
		}
		if seen[song] {
			continue
		}
		seen[song] = true
		cleaned = append(cleaned, song)
	}

	for i, j := 0, len(cleaned)-1; i < j; i, j = i+1, j-1 {
		cleaned[i], cleaned[j] = cleaned[j], cleaned[i]
	}

	effectiveSize := GlobalConfig.App.MaxHistorySize
	if len(playlist) > 0 && len(playlist) < effectiveSize {
		effectiveSize = len(playlist)
	}
	if len(cleaned) > effectiveSize {
		cleaned = cleaned[len(cleaned)-effectiveSize:]
	}

	return cleaned
}

// NextSong switches to the next song.
//
// NextSong 切换到下一首歌曲。
func (a *App) NextSong() {
	a.actionQueue <- func() {
		if playerPage, ok := a.pages[0].(*PlayerPage); ok {
			playerPage.playNextSong()
		}
	}
}

// PreviousSong switches to the previous song.
//
// PreviousSong 切换到上一首歌曲。
func (a *App) PreviousSong() {
	a.actionQueue <- func() {
		if playerPage, ok := a.pages[0].(*PlayerPage); ok {
			playerPage.playPreviousSong()
		}
	}
}

// setPlayMode switches to the given playback mode, persisting the choice,
// rebuilding the playback chain and announcing the matching MPRIS state.
//
// setPlayMode 切换到给定播放模式，持久化该选择、重建播放链
// 并广播对应的 MPRIS 状态。
func (a *App) setPlayMode(mode int) {
	oldMode := a.playMode
	a.playMode = mode
	if oldMode != 2 && mode == 2 {
		a.switchedToRandom = true
	} else {
		a.switchedToRandom = false
	}
	if err := SavePlayMode(mode); err != nil {
		l.Warnf("failed to save play mode: %v\n\n警告: 保存播放模式失败: %v", err, err)
	}
	a.rebuildChainForPlaybackMode()
	if a.mprisServer != nil {
		a.mprisServer.updatePlayMode(mode)
	}
}

// SaveSettings saves the current volume and playback rate to the storage file.
//
// SaveSettings 将当前的音量和播放速度保存到存储文件。
func (a *App) SaveSettings() {
	if !GlobalConfig.App.RememberVolume && !GlobalConfig.App.RememberPlaybackRate {
		return
	}

	storageData, err := loadStorageData()
	if err != nil {
		l.Warnf("could not load storage data to save settings: %v\n\n无法加载存储数据以保存设置: %v", err, err)
		return
	}

	if GlobalConfig.App.RememberVolume {
		roundedVolume := math.Round(a.linearVolume*100) / 100
		storageData.Volume = &roundedVolume
	}
	if GlobalConfig.App.RememberPlaybackRate {
		roundedPlaybackRate := math.Round(a.playbackRate*100) / 100
		storageData.PlaybackRate = &roundedPlaybackRate
	}

	if err := saveStorageData(storageData); err != nil {
		l.Warnf("could not save settings to storage: %v\n\n无法保存设置到存储: %v", err, err)
	}
}

// Run starts the application's main event loop.
//
// Run 启动应用程序的主事件循环。
func (a *App) Run() error {
	// Screen is now cleared and cursor is handled in main
	// 屏幕清理和光标处理现在在 main 函数中进行

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGWINCH, syscall.SIGINT)
	defer signal.Stop(sigCh)

	keyCh := make(chan rune)
	go func() {
		// This goroutine reads runes and sends them to a channel,
		// decoupling raw input reading from the logic of parsing escape sequences.
		//
		// 这个goroutine读取rune并将其发送到一个通道，
		// 将原始输入读取与解析转义序列的逻辑解耦。
		keys := make(chan rune)
		go func() {
			reader := bufio.NewReader(os.Stdin)
			for {
				r, _, err := reader.ReadRune()
				if err != nil {
					close(keys)
					return
				}
				keys <- r
			}
		}()

		for {
			r, ok := <-keys
			if !ok {
				return
			}

			// If it's not an escape character, process it directly.
			// 如果不是转义字符，直接处理。
			if r != '\x1b' {
				switch r {
				case '\r', '\n':
					keyCh <- KeyEnter
				case 8, 127:
					keyCh <- KeyBackspace
				default:
					keyCh <- r
				}
				continue
			}

			// It's an escape character. Use a timeout to check for more characters.
			// 是一个转义字符。使用超时来检查是否还有更多字符。
			select {
			case nextRune := <-keys:
				if nextRune == '[' {
					consumeCSISequence(keys, keyCh)
				} else {
					// It's an Alt+key sequence. Set the high bit to encode the Alt modifier.
					// 这是Alt+键序列。设置高位来编码Alt修饰符。
					if nextRune > 0 && nextRune < 0x80 {
						keyCh <- nextRune | 0x80
					} else {
						keyCh <- nextRune
					}
				}
			case <-time.After(25 * time.Millisecond):
				// Standalone ESC press.
				// 单独的ESC键按下。
				keyCh <- r
			}
		}
	}()

	ticker := time.NewTicker(time.Second / 2)
	defer ticker.Stop()

	a.pollTimer = time.NewTimer(time.Hour)
	defer a.pollTimer.Stop()
	a.resetPollTimer()

	fmt.Print("\x1b[2J\x1b[3J\x1b[H")
	a.pages[a.currentPageIndex].Init()
	a.pages[a.currentPageIndex].View()

	for {
		currentPage := a.pages[a.currentPageIndex]
		select {
		case action := <-a.actionQueue:
			a.beginFrame()
			action()
			a.redrawOverlay()
			a.endFrame()

		case key := <-keyCh:
			if a.overlayOpen() {
				if a.handleOverlayKey(key) {
					if a.switchedToRandom {
						a.recordCurrentSongToHistory()
					}
					return nil
				}
				continue
			}
			if IsKey(key, GlobalConfig.Keymap.Global.Quit) {
				if tryPageBack(currentPage) {
					currentPage.View()
				} else if wantsQuitConfirm(currentPage) {
					a.confirmQuitOpen = true
					a.drawQuitPrompt()
				} else {
					if a.switchedToRandom {
						a.recordCurrentSongToHistory()
					}
					return nil
				}
			} else if isActivelySearching(currentPage) {
				// In search mode, pass all keys to the page's handler first.
				// 在搜索模式下，优先将所有按键传递给页面的处理器。
				_, needsRedraw, err := currentPage.HandleKey(key)
				if err != nil {
					return nil
				}
				if needsRedraw {
					currentPage.View()
				}
			} else if IsKey(key, GlobalConfig.Keymap.Global.ShowHelp) {
				a.helpOpen = true
				a.drawHelpPage()
			} else if IsKey(key, GlobalConfig.Keymap.Global.CyclePages) {
				a.switchToPage((a.currentPageIndex + 1) % len(a.pages))
			} else if target := pageIndexForKey(key); target >= 0 {
				a.switchToPage(target)
			} else {
				_, needsRedraw, err := currentPage.HandleKey(key)
				if err != nil {
					return nil
				}
				if needsRedraw {
					currentPage.View()
				}
			}

		case sig := <-sigCh:
			if sig == syscall.SIGINT {
				if a.switchedToRandom {
					a.recordCurrentSongToHistory()
				}
				return nil
			}
			a.beginFrame()
			if !a.helpOpen {
				if err := currentPage.HandleSignal(sig); err != nil {
					a.endFrame()
					return err
				}
			}
			a.redrawOverlay()
			a.endFrame()

		case <-a.quitChan:
			if a.switchedToRandom {
				a.recordCurrentSongToHistory()
			}
			return nil

		case <-a.pollTimer.C:
			a.beginFrame()
			a.pollLibrary()
			a.redrawOverlay()
			a.endFrame()
			a.resetPollTimer()

		case <-ticker.C:
			a.beginFrame()
			a.tickPlayback()
			if !a.helpOpen {
				currentPage.Tick()
			}
			a.redrawOverlay()
			a.endFrame()
		}
	}
}

// isActivelySearching checks if the user is currently typing in a search prompt.
//
// isActivelySearching 检查用户当前是否正在输入搜索提示。
func isActivelySearching(page Page) bool {
	if lib, ok := page.(*Library); ok {
		return lib.isSearching
	}
	if pl, ok := page.(*PlayList); ok {
		return pl.isSearching
	}
	return false
}

// tryPageBack performs one outward step on the given page: leave the search
// input, clear the search results or step out of a directory. It reports
// whether the page still had somewhere to go; when false the quit flow runs.
//
// tryPageBack 在给定页面上执行一步向外操作：退出搜索输入、清除搜索结果或退出一层目录。
// 返回值表示页面是否还有可后退的空间；为 false 时转而执行退出流程。
func tryPageBack(page Page) bool {
	switch p := page.(type) {
	case *Library:
		return p.escapeBack()
	case *PlayList:
		return p.escapeBack()
	}
	return false
}

// version is the release version, kept in sync with the GitHub release tag
// and the AUR pkgver.
//
// version 是发布版本号，与 GitHub release tag 和 AUR pkgver 保持一致。
const version = "v0.7.3"

func main() {
	defer cleanupTempCoverFiles()

	if len(os.Args) >= 2 {
		arg := os.Args[1]
		if arg == "--version" || arg == "-v" || arg == "-V" {
			fmt.Printf("bm %s\n", version)
			return
		}
		if arg == "help" || arg == "-h" || arg == "-help" || arg == "--help" {
			displayHelp()
			return
		}

		info, err := os.Stat(arg)
		if err != nil {
			l.Fatalf("Unable to access path: %v\n\n无法访问路径: %v", err, err)
		}
		if !info.IsDir() {
			if !isAudioFile(arg) {
				l.Fatalf("Unsupported audio file: %s (supported: FLAC, MP3, WAV, OGG)\n\n不支持的音频文件: %s（支持: FLAC, MP3, WAV, OGG）", arg, arg)
			}
			songPath, err := filepath.Abs(arg)
			if err != nil {
				l.Fatalf("Unable to get absolute path: %v\n\n无法获取绝对路径: %v", err, err)
			}
			dirPath, err := validateSongInput(songPath)
			if err != nil {
				l.Fatalf("%v", err)
			}

			fmt.Print("\x1b[?1049h\x1b[?25l")
			defer fmt.Print("\x1b[2J\x1b[?1049l\x1b[?25h")

			oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
			if err != nil {
				l.Fatalf("failed to set raw mode: %v\n\n设置原始模式失败: %v", err, err)
			}
			defer term.Restore(int(os.Stdin.Fd()), oldState)

			if err := runApplication(dirPath, songPath); err != nil {
				l.Fatalf("%v", err)
			}
			return
		}
	}

	dirPath, err := validateInputsAndConfig()
	if err != nil {
		l.Fatalf("%v", err)
	}

	fmt.Print("\x1b[?1049h\x1b[?25l")
	defer fmt.Print("\x1b[2J\x1b[?1049l\x1b[?25h")

	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		l.Fatalf("failed to set raw mode: %v\n\n设置原始模式失败: %v", err, err)
	}
	defer term.Restore(int(os.Stdin.Fd()), oldState)

	if err := runApplication(dirPath, ""); err != nil {
		l.Fatalf("%v", err)
	}
}

// validateConfig loads the configuration file and checks the option
// constraints that every session shares.
//
// validateConfig 加载配置文件并检查所有会话共有的选项约束。
func validateConfig() error {
	if err := LoadConfig(); err != nil {
		return fmt.Errorf("Failed to load config: %v\n\n加载配置失败: %v", err, err)
	}

	return nil
}

// isInsideDir reports whether file lives under dir once symlinks are resolved,
// falling back to a lexical comparison when a path cannot be resolved.
//
// isInsideDir 判断 file 是否位于 dir 之下，解析符号链接后比较；
// 路径无法解析时回退为词法比较。
func isInsideDir(dir, file string) (bool, error) {
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		resolvedDir = filepath.Clean(dir)
	}
	resolvedFile, err := filepath.EvalSymlinks(file)
	if err != nil {
		resolvedFile = filepath.Clean(file)
	}
	rel, err := filepath.Rel(resolvedDir, resolvedFile)
	if err != nil {
		return false, err
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// validateSongInput validates a song argument and resolves the remembered
// music library the song must belong to. It errors when no music folder has
// been set up yet, when the folder is unreachable, when the song is outside
// the folder, or when the song cannot be decoded.
//
// validateSongInput 校验歌曲参数并解析其必须归属的记忆音乐库。
// 尚未设置过歌曲文件夹、文件夹不可访问、歌曲不在文件夹内或歌曲无法解码时返回错误。
func validateSongInput(songPath string) (string, error) {
	if err := validateConfig(); err != nil {
		return "", err
	}

	storageData, err := loadStorageData()
	if err != nil {
		return "", fmt.Errorf("Error loading storage data: %v\n\n加载存储数据时出错: %v", err, err)
	}
	if storageData.LibraryPath == "" {
		return "", fmt.Errorf("No music folder has been set up yet.\nPlease set `session_memory` to at least 1 in the config file and run `%s <music_directory>` once first.\n\n尚未设置过歌曲文件夹。\n请先在配置文件中将 `session_memory` 设为 1 以上，并运行一次 `%s <音乐目录>`。", os.Args[0], os.Args[0])
	}

	dirPath := storageData.LibraryPath
	info, err := os.Stat(dirPath)
	if err != nil {
		return "", fmt.Errorf("Unable to access the saved music folder: %s\n\n无法访问已保存的歌曲文件夹: %s", dirPath, dirPath)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("The saved music folder is not a directory: %s\n\n已保存的歌曲文件夹不是目录: %s", dirPath, dirPath)
	}

	inside, err := isInsideDir(dirPath, songPath)
	if err != nil {
		return "", fmt.Errorf("Unable to compare paths: %v\n\n无法比较路径: %v", err, err)
	}
	if !inside {
		return "", fmt.Errorf("The song is not inside your music folder (%s):\n%s\n\n这首歌不在你的歌曲文件夹内（%s）:\n%s", dirPath, songPath, dirPath, songPath)
	}

	dec, _, err := decodeAudioFile(songPath)
	if err != nil {
		return "", fmt.Errorf("Failed to decode audio: %v\n\n解码音频失败: %v", err, err)
	}
	dec.Close()

	return dirPath, nil
}

// validateInputsAndConfig resolves the music library directory for a normal
// session, loading the configuration and remembering the path when asked to.
//
// validateInputsAndConfig 为常规会话解析音乐库目录，
// 加载配置并在需要时记住该路径。
func validateInputsAndConfig() (string, error) {
	if err := validateConfig(); err != nil {
		return "", err
	}

	var dirPath string
	if len(os.Args) >= 2 {
		dirPath = os.Args[1]
	}

	if GlobalConfig.App.SessionMemory >= 1 && dirPath == "" {
		storageData, err := loadStorageData()
		if err != nil {
			return "", fmt.Errorf("Error loading storage data: %v\n\n加载存储数据时出错: %v", err, err)
		}
		if storageData.LibraryPath == "" {
			return "", fmt.Errorf("`session_memory` is enabled but no path has been saved yet.\nPlease provide a directory path once for future use.\n\nUsage: %s <music_directory>\n\n`session_memory` 已启用，但尚未保存任何路径。\n请提供一次目录路径以便将来使用。 \n\n用法: %s <music_directory>", os.Args[0], os.Args[0])
		}
		dirPath = storageData.LibraryPath
	}

	if GlobalConfig.App.SessionMemory < 1 && dirPath == "" {
		return "", fmt.Errorf("Please enter a music directory path.\nIf you want the application to remember the path, set `session_memory` to at least 1 in the config file.\n\nUsage: %s <music_directory>\n\n请输入音乐目录路径。\n如果希望应用记住该路径，请在配置文件中将 `session_memory` 设为 1 以上。\n\n用法: %s <music_directory>", os.Args[0], os.Args[0])
	}

	info, err := os.Stat(dirPath)
	if err != nil {
		return "", fmt.Errorf("Unable to access path: %v\n\n无法访问路径: %v", err, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("Input path must be a directory, not a file\n\n输入路径必须是目录，而不是文件")
	}

	if GlobalConfig.App.SessionMemory >= 1 {
		absPath, err := filepath.Abs(dirPath)
		if err != nil {
			l.Warnf("Unable to get absolute path: %v\n\n警告: 无法获取绝对路径: %v", err, err)
		} else {
			if err := SaveLibraryPath(absPath); err != nil {
				l.Warnf("Unable to save music library path: %v\n\n警告: 无法保存音乐库路径: %v", err, err)
			}
		}
	}

	return dirPath, nil
}

// runApplication runs the full player for the given music library. When
// songPath is not empty, the song is added to the playlist and played right
// away with the repeat-one mode selected.
//
// runApplication 为给定音乐库运行完整播放器。songPath 非空时，
// 该歌曲会被加入播放列表并立即播放，同时切换到单曲循环模式。
func runApplication(dirPath string, songPath string) error {
	storageData, err := loadStorageData()
	if err != nil {
		return fmt.Errorf("Error loading storage data: %v\n\n加载存储数据时出错: %v", err, err)
	}

	cellW, cellH, _ := getCellSize()
	if cellW <= 0 || cellH <= 0 {
		cellW, cellH = 10, 20
	}

	sampleRate := beep.SampleRate(44100)
	speaker.Init(sampleRate, sampleRate.N(time.Second/30))

	playlist, err := LoadPlaylist(dirPath)
	if err != nil {
		l.Warnf("Could not load playlist: %v\n\n警告: 无法加载播放列表: %v", err, err)
		playlist = make([]string, 0)
	}

	if songPath != "" && !slices.Contains(playlist, songPath) {
		playlist = append(playlist, songPath)
		if err := SavePlaylist(playlist, dirPath); err != nil {
			l.Warnf("Could not save playlist: %v\n\n警告: 无法保存播放列表: %v", err, err)
		}
	}

	playHistory, err := LoadPlayHistory(dirPath)
	if err != nil {
		l.Warnf("Could not load play history: %v\n\n警告: 无法加载播放历史: %v", err, err)
		playHistory = make([]string, 0)
	}

	playHistory = sanitizePlayHistory(playHistory, playlist)
	if err := SavePlayHistory(playHistory, dirPath); err != nil {
		l.Warnf("Could not save sanitized play history: %v\n\n警告: 无法保存清理后的播放历史: %v", err, err)
	}

	app := &App{
		player:               nil,
		mprisServer:          nil,
		currentPageIndex:     0,
		Playlist:             playlist,
		LibraryPath:          dirPath,
		playMode:             resolvePlayMode(GlobalConfig.App.DefaultPlayMode),
		volume:               0,
		linearVolume:         1.0,
		playbackRate:         1.0,
		actionQueue:          make(chan func(), 10),
		sampleRate:           sampleRate,
		playHistory:          playHistory,
		historyIndex:         len(playHistory) - 1,
		isNavigatingHistory:  false,
		corruptedFiles:       make(map[string]bool),
		switchedToRandom:     false,
		quitChan:             make(chan struct{}),
		notificationsEnabled: GlobalConfig.App.EnableNotifications,
		coverCards:           make(map[coverCardKey]coverCard),
		coverPending:         make(map[coverCardKey]bool),
		coverSem:             make(chan struct{}, 4),
	}
	app.setPlaylist(playlist)
	inMultiplexer := inTerminalMultiplexer()
	app.forcedTextMode = inMultiplexer
	app.diffRender = inMultiplexer

	if GlobalConfig.App.DefaultPage == 3 {
		savedPage, err := LoadPage()
		if err != nil {
			l.Warnf("Could not load saved page: %v\n\n无法加载已保存的页面: %v", err, err)
			app.currentPageIndex = 0
		} else {
			app.currentPageIndex = savedPage
		}
	} else {
		app.currentPageIndex = GlobalConfig.App.DefaultPage
	}

	if GlobalConfig.App.RememberVolume && storageData.Volume != nil {
		app.linearVolume = *storageData.Volume
		if app.linearVolume == 0 {
			app.volume = -10
		} else {
			app.volume = math.Log2(app.linearVolume)
		}
	}

	if GlobalConfig.App.RememberPlaybackRate && storageData.PlaybackRate != nil {
		app.playbackRate = *storageData.PlaybackRate
	}

	// Load saved play mode
	// If default play mode is 3 (memory), use saved play mode
	savedPlayMode, err := LoadPlayMode()
	if err != nil {
		l.Warnf("Could not load saved play mode: %v\n\n无法加载已保存的播放模式: %v", err, err)
	} else if GlobalConfig.App.DefaultPlayMode == 3 {
		app.playMode = savedPlayMode
	}

	if songPath != "" {
		app.setPlayMode(0)
	}

	initialLayout := resolveInitialLayout()

	playerPage := NewPlayerPage(app, "", cellW, cellH, initialLayout)
	playListPage := NewPlayList(app)
	libraryPage := NewLibraryWithPath(app, dirPath)
	app.pages = []Page{playerPage, playListPage, libraryPage}

	if app.currentPageIndex < 0 || app.currentPageIndex >= len(app.pages) {
		app.currentPageIndex = 0
	}

	if songPath != "" {
		if err := app.PlaySongWithSwitchAndRender(songPath, true, false); err != nil {
			return fmt.Errorf("Failed to play song: %v\n\n播放歌曲失败: %v", err, err)
		}
	} else if GlobalConfig.App.SessionMemory >= 3 {
		currentSong, err := LoadCurrentSong(dirPath)
		if err != nil {
			l.Warnf("Could not load current song: %v\n\n无法加载当前歌曲: %v", err, err)
		}

		var songToPlay string
		if currentSong != "" {
			songToPlay = currentSong
		} else if len(app.playHistory) > 0 {
			songToPlay = app.playHistory[len(app.playHistory)-1]
		}

		if songToPlay != "" {
			if !songExistsInPlaylist(songToPlay, app.Playlist) {
				l.Warnf("Last played song not found in playlist: %s\n\n上次播放的歌曲未在播放列表中找到: %s", songToPlay, songToPlay)
				app.setCurrentSong("")
				if playerPage, ok := app.pages[0].(*PlayerPage); ok {
					playerPage.UpdateSong("")
				}
			} else {
				switchToPlayer := app.currentPageIndex == 0
				err := app.PlaySongWithSwitchAndRender(songToPlay, switchToPlayer, false)
				if err != nil {
					l.Warnf("Could not autostart last played song: %v\n\n无法自动启动上次播放的歌曲: %v", err, err)
				}
			}
		}
	}

	return app.Run()
}

// MarkFileAsCorrupted marks a file as corrupted.
//
// MarkFileAsCorrupted 标记一个文件为已损坏。
func (a *App) MarkFileAsCorrupted(filePath string) {
	a.corruptedFiles[filePath] = true
}

// IsFileCorrupted checks if a file is marked as corrupted.
//
// IsFileCorrupted 检查一个文件是否被标记为已损坏。
func (a *App) IsFileCorrupted(filePath string) bool {
	return a.corruptedFiles[filePath]
}

func displayHelp() {
	const (
		reset   = "\033[0m"
		bold    = "\033[1m"
		cyan    = "\033[36m"
		green   = "\033[32m"
		yellow  = "\033[33m"
		magenta = "\033[35m"
	)

	fmt.Println()
	fmt.Println(bold + "BM Terminal Music Player" + reset)
	fmt.Println()
	fmt.Println(bold + "USAGE:" + reset)
	fmt.Println("  " + cyan + "bm" + reset + " [COMMANDS]")
	fmt.Println()
	fmt.Println(bold + "COMMANDS:" + reset)
	fmt.Println("  " + green + "bm" + reset + "                          Start player with interactive library selection")
	fmt.Println("  " + green + "bm <directory>" + reset + "              Start player with specified music library")
	fmt.Println("  " + green + "bm <audio-file>" + reset + "             Add a song from the music folder to the playlist and play it")
	fmt.Println("  " + green + "bm help, -h, -help, --help" + reset + "  Show this help message")
	fmt.Println("  " + green + "bm --version, -v, -V" + reset + "        Show version")
	fmt.Println()
	fmt.Println(bold + "SUPPORTED FORMATS:" + reset)
	fmt.Println("  " + yellow + "FLAC, MP3, WAV, OGG" + reset)
	fmt.Println()
	fmt.Println(bold + "CONFIGURATION:" + reset)
	fmt.Println("  Configuration file: " + cyan + "~/.config/BM/config.toml" + reset)
	fmt.Println()
}
