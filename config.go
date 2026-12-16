package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed default_config.toml
var defaultConfigContent string

//go:embed default.jpg
var defaultCoverImage []byte

// Key is a custom type to handle a single key or a list of keys in the TOML file.
//
// Key 是一个自定义类型，用于处理TOML文件中的单个或多个按键配置。
type Key []string

// UnmarshalTOML allows the Key type to be parsed from either a string or a list of strings.
//
// UnmarshalTOML 允许 Key 类型从字符串或字符串列表解析。
func (k *Key) UnmarshalTOML(data []byte) error {
	var single string
	if err := toml.Unmarshal(data, &single); err == nil {
		*k = []string{single}
		return nil
	}

	var multi []string
	if err := toml.Unmarshal(data, &multi); err == nil {
		*k = multi
		return nil
	}

	return fmt.Errorf("key must be a string or a list of strings\n\n键必须是字符串或字符串列表")
}

// IconsConfig holds the customizable icons used in the player UI.
//
// IconsConfig 保存播放器UI中可自定义的图标。
type IconsConfig struct {
	Play            string `toml:"play"`
	Pause           string `toml:"pause"`
	ProgressFilled  string `toml:"progress_filled"`
	ProgressEmpty   string `toml:"progress_empty"`
	RepeatOne       string `toml:"repeat_one"`
	RepeatAll       string `toml:"repeat_all"`
	Shuffle         string `toml:"shuffle"`
	NotificationOn  string `toml:"notifications_on"`
	NotificationOff string `toml:"notifications_off"`
}

// Config holds the application's configuration, loaded from a TOML file.
//
// Config 保存从TOML文件加载的应用程序配置。
type Config struct {
	Keymap      Keymap                 `toml:"keymap"`
	App         AppConfig              `toml:"app"`
	Icons       map[string]IconsConfig `toml:"icons"`
	ActiveIcons *IconsConfig           `toml:"-"`
}

// AppConfig holds application-level configuration settings.
//
// AppConfig 保存应用程序级别的配置设置。
type AppConfig struct {
	MaxHistorySize             int    `toml:"max_history_size"`
	SwitchDebounceMs           int    `toml:"switch_debounce_ms"`
	LayoutDebounceMs           int    `toml:"layout_debounce_ms"`
	DefaultPage                int    `toml:"default_page"`
	DefaultPlayMode            int    `toml:"default_play_mode"`
	DefaultSort                int    `toml:"default_sort"`
	DefaultNameDisplayLibrary  int    `toml:"default_name_display_library"`
	DefaultNameDisplayPlaylist int    `toml:"default_name_display_playlist"`
	SyncNameDisplay            bool   `toml:"sync_name_display"`
	DefaultLayout              int    `toml:"default_layout"`
	SessionMemory              int    `toml:"session_memory"`
	ConfirmQuitPlayer          bool   `toml:"confirm_quit_player"`
	ConfirmQuitPlaylist        bool   `toml:"confirm_quit_playlist"`
	ConfirmQuitLibrary         bool   `toml:"confirm_quit_library"`
	HelpLanguage               string `toml:"help_language"`
	RememberVolume             bool   `toml:"remember_volume"`
	RememberPlaybackRate       bool   `toml:"remember_playback_rate"`
	DefaultColorR              int    `toml:"default_color_r"`
	DefaultColorG              int    `toml:"default_color_g"`
	DefaultColorB              int    `toml:"default_color_b"`
	ImageProtocol              string `toml:"image_protocol"`
	EnableNotifications        bool   `toml:"enable_notifications"`
	LibraryPath                string `toml:"library_path"`
	Storage                    string `toml:"storage"`
	DefaultCoverPath           string `toml:"default_cover_path"`
	EnableFolderCovers         bool   `toml:"enable_folder_covers"`
	FolderCoverImage           bool   `toml:"folder_cover_image"`
	FolderCoverMode            int    `toml:"folder_cover_mode"`
	FolderCoverScanLimit       int    `toml:"folder_cover_scan_limit"`
	Icons                      string `toml:"icons"`
	ShuffleHistoryWindow       int    `toml:"shuffle_history_window"`
	MaxSearchDirs              int    `toml:"max_search_dirs"`
	MinColumnWidth             int    `toml:"min_column_width"`
	ProgressBarWidth           int    `toml:"progress_bar_width"`
	LibraryRefreshMs           int    `toml:"library_refresh_ms"`
	LibraryRefreshBgMs         int    `toml:"library_refresh_bg_ms"`
	// LibraryEnterJump decides whether the Library page leaves for the Player
	// page after its play key starts a song. false keeps the Library page on
	// screen and only starts the song.
	//
	// LibraryEnterJump 决定媒体库页面的播放键开始播放后是否跳转到
	// 播放器页面。false 时停留在媒体库页面，只开始播放。
	LibraryEnterJump bool `toml:"library_enter_jump"`
	// PlaylistEnterJump decides whether the PlayList page leaves for the
	// Player page after its play key starts a song.
	//
	// PlaylistEnterJump 决定播放列表页面的播放键开始播放后是否
	// 跳转到播放器页面。
	PlaylistEnterJump bool `toml:"playlist_enter_jump"`
	// LibrarySearchEnterJump decides whether the Library search results leave
	// for the Player page after the play key starts a song.
	//
	// LibrarySearchEnterJump 决定媒体库搜索结果是否跳转到播放器页面，
	// 在搜索结果里用播放键开始播放歌曲之后生效。
	LibrarySearchEnterJump bool `toml:"library_search_enter_jump"`
	// PlaylistSearchEnterJump decides whether the PlayList search results leave
	// for the Player page after the play key starts a song.
	//
	// PlaylistSearchEnterJump 决定播放列表搜索结果是否跳转到播放器页面，
	// 在搜索结果里用播放键开始播放歌曲之后生效。
	PlaylistSearchEnterJump bool `toml:"playlist_search_enter_jump"`
	// LibrarySearchPersist keeps the Library search view across page switches.
	// true returns to the search results, false comes back on the directory
	// listing of the current path.
	//
	// LibrarySearchPersist 让媒体库的搜索视图在切页后保留。
	// true 时切回搜索结果，false 时回到当前路径的目录列表。
	LibrarySearchPersist bool `toml:"library_search_persist"`
	// PlaylistSearchPersist keeps the PlayList search view across page switches.
	// true returns to the search results, false comes back on the whole playlist
	// with the cursor at the top.
	//
	// PlaylistSearchPersist 让播放列表的搜索视图在切页后保留。
	// true 时切回搜索结果，false 时回到整个播放列表且光标在顶部。
	PlaylistSearchPersist bool `toml:"playlist_search_persist"`
}

// Keymap defines all the keybindings for the application, organized by page.
//
// Keymap 定义了应用程序的所有按键绑定，按页面组织。
type Keymap struct {
	Global   GlobalKeymap   `toml:"global"`
	Player   PlayerKeymap   `toml:"player"`
	Library  LibraryKeymap  `toml:"library"`
	Playlist PlaylistKeymap `toml:"playlist"`
}

// GlobalKeymap holds keybindings that work across all pages.
//
// GlobalKeymap 保存适用于所有页面的全局按键绑定。
type GlobalKeymap struct {
	Quit             Key `toml:"Quit"`
	ShowHelp         Key `toml:"ShowHelp"`
	CyclePages       Key `toml:"CyclePages"`
	SwitchToPlayer   Key `toml:"SwitchToPlayer"`
	SwitchToPlayList Key `toml:"SwitchToPlayList"`
	SwitchToLibrary  Key `toml:"SwitchToLibrary"`
}

// PlayerKeymap holds keybindings specific to the Player page.
//
// PlayerKeymap 保存播放器页面特有的按键绑定。
type PlayerKeymap struct {
	TogglePause         Key `toml:"TogglePause"`
	SeekForward         Key `toml:"SeekForward"`
	SeekBackward        Key `toml:"SeekBackward"`
	VolumeUp            Key `toml:"VolumeUp"`
	VolumeDown          Key `toml:"VolumeDown"`
	RateUp              Key `toml:"RateUp"`
	RateDown            Key `toml:"RateDown"`
	NextSong            Key `toml:"NextSong"`
	PrevSong            Key `toml:"PrevSong"`
	TogglePlayMode      Key `toml:"TogglePlayMode"`
	ToggleTextColor     Key `toml:"ToggleTextColor"`
	Reset               Key `toml:"Reset"`
	ToggleLayout        Key `toml:"ToggleLayout"`
	ToggleNotifications Key `toml:"ToggleNotifications"`
}

// LibraryKeymap holds keybindings for the Library page.
//
// LibraryKeymap 保存媒体库页面的按键绑定。
type LibraryKeymap struct {
	// Normal mode keybindings
	// 普通模式按键绑定
	NavUp           Key `toml:"NavUp"`
	NavDown         Key `toml:"NavDown"`
	NavEnterDir     Key `toml:"NavEnterDir"`
	NavExitDir      Key `toml:"NavExitDir"`
	ToggleSelect    Key `toml:"ToggleSelect"`
	ToggleSelectAll Key `toml:"ToggleSelectAll"`
	PlaySong        Key `toml:"PlaySong"`
	Search          Key `toml:"Search"`
	Sort            Key `toml:"Sort"`
	NameDisplay     Key `toml:"NameDisplay"`

	// Search mode keybindings
	// 搜索模式按键绑定
	SearchMode SearchModeKeymap `toml:"SearchMode"`
}

// SearchModeKeymap holds keybindings specific to search mode.
//
// SearchModeKeymap 保存搜索模式特有的按键绑定。
type SearchModeKeymap struct {
	ConfirmSearch   Key `toml:"ConfirmSearch"`
	EscapeSearch    Key `toml:"EscapeSearch"`
	SearchBackspace Key `toml:"SearchBackspace"`
}

// PlaylistKeymap holds keybindings for the Playlist page.
//
// PlaylistKeymap 保存播放列表页面的按键绑定。
type PlaylistKeymap struct {
	// Normal mode keybindings
	// 普通模式按键绑定
	NavUp       Key `toml:"NavUp"`
	NavDown     Key `toml:"NavDown"`
	RemoveSong  Key `toml:"RemoveSong"`
	PlaySong    Key `toml:"PlaySong"`
	Search      Key `toml:"Search"`
	NameDisplay Key `toml:"NameDisplay"`

	// Search mode keybindings
	// 搜索模式按键绑定
	SearchMode SearchModeKeymap `toml:"SearchMode"`
}

// GlobalConfig is the global configuration instance.
//
// GlobalConfig 是全局配置实例。
var GlobalConfig *Config

// specialKeyMap maps string representations of special keys to their rune values.
//
// specialKeyMap 将特殊按键的字符串表示映射到它们的符文值。
var specialKeyMap = map[string]rune{
	"enter":      KeyEnter,
	"space":      ' ',
	"backspace":  KeyBackspace,
	"esc":        '\x1b',
	"tab":        '\t',
	"arrowup":    KeyArrowUp,
	"arrowdown":  KeyArrowDown,
	"arrowleft":  KeyArrowLeft,
	"arrowright": KeyArrowRight,
	"up":         KeyArrowUp,
	"down":       KeyArrowDown,
	"left":       KeyArrowLeft,
	"right":      KeyArrowRight,
}

// stringToRune converts a key string from the config to its corresponding rune.
//
// stringToRune 将配置文件中的按键字符串转换为对应的符文。
func stringToRune(s string) (rune, error) {
	s = strings.ToLower(s)
	if r, ok := specialKeyMap[s]; ok {
		return r, nil
	}
	if len(s) == 1 {
		return rune(s[0]), nil
	}
	return 0, fmt.Errorf("invalid key: '%s'\n\n无效的键: '%s'", s, s)
}

// LoadConfig loads the configuration from ~/.config/BM/config.toml.
// If the file doesn't exist, it creates it with default values.
// Also ensures the default cover image is copied to the config directory.
//
// LoadConfig 从 ~/.config/BM/config.toml 加载配置。
// 如果文件不存在，它会使用默认值创建它。
// 同时确保默认封面图片被复制到配置目录。
func LoadConfig() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("could not get user home directory: %v\n\n无法获取用户主目录: %v", err, err)
	}
	configPath := filepath.Join(home, ".config", "BM")
	if err := os.MkdirAll(configPath, 0755); err != nil {
		return fmt.Errorf("could not create config directory: %v\n\n无法创建配置目录: %v", err, err)
	}

	// Copy default cover image if it doesn't exist
	defaultCoverPath := filepath.Join(configPath, "default.jpg")
	if _, err := os.Stat(defaultCoverPath); os.IsNotExist(err) {
		if err := os.WriteFile(defaultCoverPath, defaultCoverImage, 0644); err != nil {
			return fmt.Errorf("could not write default cover image: %v\n\n无法写入默认封面图片: %v", err, err)
		}
	}

	configFile := filepath.Join(configPath, "config.toml")

	if _, err := os.Stat(configFile); os.IsNotExist(err) {
		if err := os.WriteFile(configFile, []byte(defaultConfigContent), 0644); err != nil {
			return fmt.Errorf("could not write default config file: %v\n\n无法写入默认配置文件: %v", err, err)
		}
		var config Config
		if _, err := toml.Decode(defaultConfigContent, &config); err != nil {
			return fmt.Errorf("could not decode default config: %v\n\n无法解析默认配置: %v", err, err)
		}
		GlobalConfig = &config
	} else {
		if err := updateConfigFile(configFile); err != nil {
			return fmt.Errorf("could not update config file: %v\n\n无法更新配置文件: %v", err, err)
		}
		var config Config
		if _, err := toml.DecodeFile(configFile, &config); err != nil {
			return fmt.Errorf("could not decode config file: %v\n\n无法解析配置文件: %v", err, err)
		}
		GlobalConfig = &config
	}

	if GlobalConfig.App.SwitchDebounceMs <= 0 {
		GlobalConfig.App.SwitchDebounceMs = 200
	}
	if GlobalConfig.App.LayoutDebounceMs <= 0 {
		GlobalConfig.App.LayoutDebounceMs = 200
	}
	if GlobalConfig.App.SessionMemory < 0 || GlobalConfig.App.SessionMemory > 3 {
		GlobalConfig.App.SessionMemory = 3
	}
	if GlobalConfig.App.DefaultLayout < 0 || GlobalConfig.App.DefaultLayout > 4 {
		GlobalConfig.App.DefaultLayout = 4
	}
	if GlobalConfig.App.MinColumnWidth < 3 {
		GlobalConfig.App.MinColumnWidth = 15
	}
	if GlobalConfig.App.FolderCoverScanLimit < 0 {
		GlobalConfig.App.FolderCoverScanLimit = defaultFolderCoverScanLimit
	}
	if GlobalConfig.App.ProgressBarWidth < 20 || GlobalConfig.App.ProgressBarWidth > 300 {
		GlobalConfig.App.ProgressBarWidth = 70
	}

	resolveIconSet(GlobalConfig)

	return validateKeymap(GlobalConfig.Keymap)
}

// sectionHasKey reports whether key appears as a line inside the given TOML
// section, so the same key can be patched into several sections independently.
//
// sectionHasKey 报告 key 是否作为配置行出现在指定的 TOML 节内，使同一个键
// 可以独立地补写进多个节。
func sectionHasKey(content, section, key string) bool {
	inSection := false
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			if strings.Contains(line, section) {
				inSection = true
				continue
			}
			if inSection {
				break
			}
		}
		if inSection && strings.HasPrefix(trimmed, key) {
			return true
		}
	}
	return false
}

// stripDeprecatedKey removes a deprecated configuration key together with the
// contiguous comment block directly above it, so retired options do not linger
// in configuration files written by older versions.
//
// stripDeprecatedKey 移除废弃的配置项及其正上方连续的注释块，
// 使旧版本写入的已废弃选项不再残留于配置文件中。
func stripDeprecatedKey(content, key string) (string, bool) {
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	pending := make([]string, 0)
	changed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			pending = append(pending, line)
			continue
		}
		rest := ""
		if strings.HasPrefix(trimmed, key) {
			rest = strings.TrimSpace(trimmed[len(key):])
		}
		if rest != "" && rest[0] == '=' {
			pending = pending[:0]
			changed = true
			continue
		}
		out = append(out, pending...)
		pending = pending[:0]
		out = append(out, line)
	}
	out = append(out, pending...)
	return strings.Join(out, "\n"), changed
}

// updateConfigFile checks for missing keys in the config file and adds defaults.
//
// updateConfigFile 检查配置文件中是否有缺失的键，并添加默认值。
func updateConfigFile(configPath string) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}

	content := string(data)
	updated := false

	for _, deprecated := range []string{"confirm_quit", "default_layout_narrow", "default_layout_wide", "remember_library_path", "playlist_history", "autostart_last_played"} {
		var stripped bool
		content, stripped = stripDeprecatedKey(content, deprecated)
		if stripped {
			updated = true
		}
	}

	migrated := regexp.MustCompile(`(default_name_display_(?:library|playlist)\s*=\s*)5\b`)
	content = migrated.ReplaceAllString(content, "${1}6")

	missingKeys := []struct {
		section string
		key     string
		value   string
		comment string
	}{
		{"[keymap.global]", "ShowHelp", "    ShowHelp = [\"?\"]", "    # Show the keyboard shortcuts help page.\n    #\n    # 显示快捷键帮助页面。"},
		{"[keymap.player]", "ToggleLayout", "    ToggleLayout = [\"o\"]", "    # Toggle layout mode (only works in wide/narrow mode).\n    #\n    # 切换布局模式（仅在宽/窄模式下有效）。"},
		{"[keymap.library]", "Sort", "    Sort = [\",\"]", "    # Toggle the sort mode of the browsing lists - cycles default, modified time and selected.\n    # Does not affect search results.\n    #\n    # 切换浏览列表的排序方式 - 在默认、按修改时间、按选中之间循环。\n    # 不影响搜索结果。"},
		{"[keymap.library]", "NameDisplay", "    NameDisplay = [\".\"]", "    # Toggle the song name display mode - cycles default, hide extension, force align, title first and title first with align.\n    # Names without a \" - \" separator are always shown unchanged.\n    #\n    # 切换歌曲名显示模式 - 在默认、隐藏后缀、强制对齐、歌名在前、歌名在前且对齐之间循环。\n    # 不含 \" - \" 分隔符的名称始终原样显示。"},
		{"[keymap.library]", "PlaySong", "    PlaySong = [\"enter\"]", "    # Play the song under the cursor and add it to the playlist when it is not in it yet.\n    # A directory entry ignores this key.\n    # library_enter_jump decides whether the page switches to the Player page.\n    #\n    # 播放光标下的歌曲，它不在播放列表中时先把它加入播放列表。\n    # 目录条目忽略该键。\n    # 是否跳转到播放器页面由 library_enter_jump 决定。"},
		{"[keymap.playlist]", "NameDisplay", "    NameDisplay = [\".\"]", "    # Toggle the song name display mode - cycles default, hide extension, force align, title first and title first with align.\n    # Names without a \" - \" separator are always shown unchanged.\n    #\n    # 切换歌曲名显示模式 - 在默认、隐藏后缀、强制对齐、歌名在前、歌名在前且对齐之间循环。\n    # 不含 \" - \" 分隔符的名称始终原样显示。"},
		{"[keymap.player]", "ToggleNotifications", "    ToggleNotifications = [\"n\"]", "    # Toggle desktop notifications for song changes (runtime only, the\n    # startup state comes from enable_notifications).\n    #\n    # 切换歌曲变更的桌面通知（仅运行时生效，启动状态来自 enable_notifications）。"},
		{"[icons.default]", "notifications_on", "notifications_on = \"🕭\"", "# Song change notifications enabled icon.\n#\n# 歌曲变更通知开启图标。"},
		{"[icons.default]", "notifications_off", "notifications_off = \"✗\"", "# Song change notifications disabled icon.\n#\n# 歌曲变更通知关闭图标。"},
		{"[icons.xterm-ghostty]", "notifications_on", "notifications_on = \"🕭\"", ""},
		{"[icons.xterm-ghostty]", "notifications_off", "notifications_off = \"✗\"", ""},
		{"[app]", "max_history_size", "max_history_size = 100", "# Maximum number of history entries - limits the maximum number of playback history records.\n#\n# 最大历史记录数量 - 限制播放历史记录的最大条数"},
		{"[app]", "switch_debounce_ms", "switch_debounce_ms = 50", "# Song switching debounce time (milliseconds) - prevents rapid continuous song switching, avoiding misoperation.\n#\n# 切歌防抖时间（毫秒）- 防止快速连续切歌，避免误操作"},
		{"[app]", "default_page", "default_page = 3", "# Default starting page - the page displayed when the program starts.\n# 0 = Player page, 1 = PlayList page, 2 = Library page, 3 = memory (use saved page from last session).\n#\n# 默认启动页面 - 程序启动时显示的页面。\n# 0 = 播放器页面, 1 = 播放列表页面, 2 = 媒体库页面, 3 = 记忆（使用上次保存的页面）。"},
		{"[app]", "default_play_mode", "default_play_mode = 3", "# Default play mode - the playback mode when the program starts.\n# 0 = repeat one, 1 = repeat all, 2 = random, 3 = memory (use saved play mode from last session).\n# Memory falls back to repeat one when no play mode has been saved yet.\n#\n# 默认播放模式 - 程序启动时的播放模式。\n# 0 = 单曲循环, 1 = 列表循环, 2 = 随机播放, 3 = 记忆（使用上次保存的播放模式）。\n# 记忆模式在尚未保存播放模式时使用单曲循环。"},
		{"[app]", "default_sort", "default_sort = 3", "# Default sort mode - the sort order of the Library browsing lists when the program starts.\n# 0 = default (directories first, by name), 1 = modified time with the newest on top, 2 = selected on top, 3 = memory (use saved sort from last session).\n# Memory falls back to the default sort when no sort mode has been saved yet.\n# The sort mode can be changed at runtime from the Library page and the memory mode keeps that choice.\n#\n# 默认排序方式 - 程序启动时媒体库浏览列表的排序。\n# 0 = 默认（目录在前，按名称）, 1 = 按修改时间新的在上, 2 = 选中的在上, 3 = 记忆（使用上次保存的排序方式）。\n# 记忆模式在尚未保存排序方式时使用默认排序。\n# 排序方式可在媒体库页面运行时切换，记忆模式会沿用该选择。"},
		{"[app]", "default_name_display_library", "default_name_display_library = 6", "# Default song name display mode of the Library lists - how song file names are shown in the browsing lists and the search results.\n# 0 = default (file name as is), 1 = hide the file extension, 2 = force align, 3 = hide the extension with the title before the artist, 4 = hide the extension with the title before the artist and force align, 5 = cover card (cover on the left, title over the artist and album on the right), 6 = memory (use saved mode from last session).\n# Force align pads the first name field so the separator and the second field start in the same column in every listing.\n# The cover card mode shows one song per two rows and only works outside terminal multiplexers.\n# Names without a \" - \" separator are always shown unchanged. The mode can be changed at runtime and the memory mode keeps that choice.\n# The Library and the PlayList keep separate settings and their search results follow their page.\n#\n# 媒体库列表的默认歌曲名显示模式 - 浏览列表和搜索结果中歌曲文件名的显示方式。\n# 0 = 默认（原文件名）, 1 = 隐藏文件后缀, 2 = 强制对齐, 3 = 隐藏后缀且歌名在前歌手在后, 4 = 隐藏后缀且歌名在前歌手在后并强制对齐, 5 = 封面卡片（左侧封面，右侧上行歌名下行歌手与专辑）, 6 = 记忆（使用上次保存的模式）。\n# 强制对齐会填充第一个名称字段，使分隔符和第二个字段在每个列表内各列对齐。\n# 封面卡片模式每首歌占两行，仅在终端复用器之外可用。\n# 不含 \" - \" 分隔符的名称始终原样显示。模式可在运行时切换，记忆模式会沿用该选择。\n# 媒体库与播放列表各自独立设置，搜索结果跟随所在页面。"},
		{"[app]", "default_name_display_playlist", "default_name_display_playlist = 5", "# Default song name display mode of the PlayList - see default_name_display_library for the mode values.\n# The PlayList keeps its own setting and its search results follow it.\n#\n# 播放列表的默认歌曲名显示模式 - 模式取值见 default_name_display_library。\n# 播放列表独立设置，其搜索结果跟随该设置。"},
		{"[app]", "sync_name_display", "sync_name_display = true", "# Sync the song name display mode between the Library and the PlayList - one mode drives both pages and switching on either page applies to both.\n# Set to false to keep separate modes, the Library setting drives the Library and the PlayList setting drives the PlayList.\n#\n# 同步媒体库与播放列表的歌曲名显示模式 - 一个模式驱动两个页面，在任一页面切换都同时生效。\n# 设为 false 时各自独立，媒体库用媒体库的设置，播放列表用播放列表的设置。"},
		{"[app]", "session_memory", "session_memory = 3", "# Session memory - how much state to restore on startup.\n# 0 = nothing, 1 = remember the music folder, 2 = also the playlist, 3 = also resume the last played song.\n#\n# 会话记忆 - 启动时恢复多少状态。\n# 0 = 不记忆, 1 = 记住音乐文件夹, 2 = 同时记住播放列表, 3 = 同时继续播放上次的歌曲。"},
		{"[app]", "confirm_quit_player", "confirm_quit_player = true", "# Whether to show a quit confirmation prompt on the Player page.\n# Press enter to quit and esc to close the prompt.\n#\n# 是否在播放器页面退出时显示确认提示。\n# 按 enter 退出程序，按 esc 关闭提示。"},
		{"[app]", "confirm_quit_playlist", "confirm_quit_playlist = true", "# Whether to show a quit confirmation prompt on the PlayList page.\n# Press enter to quit and esc to close the prompt.\n#\n# 是否在播放列表页面退出时显示确认提示。\n# 按 enter 退出程序，按 esc 关闭提示。"},
		{"[app]", "confirm_quit_library", "confirm_quit_library = true", "# Whether to show a quit confirmation prompt on the Library page.\n# Press enter to quit and esc to close the prompt.\n#\n# 是否在媒体库页面退出时显示确认提示。\n# 按 enter 退出程序，按 esc 关闭提示。"},
		{"[app]", "help_language", "help_language = \"en\"", "# Language of the keyboard shortcuts help page - \"en\" for English, \"zh\" for Chinese.\n#\n# 快捷键帮助页的语言 - \"en\" 为英文，\"zh\" 为中文。"},
		{"[app]", "remember_volume", "remember_volume = true", "# Whether to remember the volume of the last playback\n#\n# 是否记住上次播放的音量"},
		{"[app]", "remember_playback_rate", "remember_playback_rate = true", "# Whether to remember the playback rate\n#\n# 是否记录播放速度"},
		{"[app]", "default_color_r", "default_color_r = 100", "# Default text color - the color used for text display when no suitable color is found from album art.\n# RGB values range from 0 to 255.\n#\n# 默认文字颜色 - 当从专辑封面中找不到合适的颜色时，用于文字显示的颜色。\n# RGB 值的范围是 0 到 255。"},
		{"[app]", "default_color_g", "default_color_g = 149", ""},
		{"[app]", "default_color_b", "default_color_b = 237", ""},
		{"[app]", "image_protocol", "image_protocol = \"auto\"", "# Image rendering protocol - determines which terminal protocol to use for displaying album art.\n# Available options: \"auto\", \"kitty\", \"sixel\", \"iterm2\"\n# \"auto\" will automatically detect the best available protocol.\n#\n# 图像渲染协议 - 决定使用哪种终端协议来显示专辑封面。\n# 可用选项: \"auto\", \"kitty\", \"sixel\", \"iterm2\"\n# \"auto\" 会自动检测最佳可用协议。"},
		{"[app]", "enable_notifications", "enable_notifications = true", "# Enable desktop notifications - whether to show desktop notifications when songs change.\n# If true, the program will send desktop notifications using the freedesktop.org standard.\n#\n# 启用桌面通知 - 是否在歌曲切换时显示桌面通知。\n# 如果为true，程序将使用freedesktop.org标准发送桌面通知。"},
		{"[app]", "storage", "storage = \"~/.config/BM/storage.json\"", "# Storage file path - used to save full path information entered by the user.\n#\n# 存储文件路径 - 用于保存用户输入的完整路径信息。"},
		{"[app]", "default_cover_path", "default_cover_path = \"~/.config/BM/default.jpg\"", "# Default cover art path - the image file to use when a song has no embedded cover art.\n# Supports JPG and PNG formats. If empty or the file doesn't exist, no cover will be shown.\n#\n# 默认封面图片路径 - 当歌曲没有内嵌封面时使用的图片文件。\n# 支持 JPG 和 PNG 格式。如果为空或文件不存在，则不显示封面。"},
		{"[app]", "enable_folder_covers", "enable_folder_covers = true", "# Enable folder cover art - when a song has no embedded cover art, search for image files\n# (jpg, jpeg, png) in the same folder and use one as the cover.\n# If multiple images are found, one is randomly selected.\n# Priority is given to files with names containing cover-related keywords (cover, folder, album, etc.)\n#\n# 启用文件夹封面功能 - 当歌曲没有内嵌封面时，在相同文件夹中搜索图片文件\n# (jpg, jpeg, png) 并使用其中一张作为封面。\n# 如果找到多个图片，随机选择一张。\n# 优先选择文件名包含封面相关关键词的图片（cover、folder、album等）"},
		{"[app]", "folder_cover_image", "folder_cover_image = true", "# Prefer the folder cover image - a directory uses its own cover image (cover, folder, album\n# and similar names win) before falling back to the song covers inside.\n# The fallback probe stops after folder_cover_scan_limit songs.\n#\n# 优先使用文件夹封面图 - 目录优先使用自身的封面图（cover、folder、album 等命名优先），\n# 再回退到内部歌曲的封面。回退探测在 folder_cover_scan_limit 首歌曲后停止。"},
		{"[app]", "folder_cover_mode", "folder_cover_mode = 1", "# Fallback cover of a directory without its own cover image - which song supplies the cover.\n# 0 = default order, 1 = newest modified song, 2 = follow the library sort mode.\n# The probe stops after folder_cover_scan_limit songs.\n#\n# 无自身封面图的目录的回退封面 - 由哪首歌提供封面。\n# 0 = 默认顺序, 1 = 最新修改的歌曲, 2 = 跟随媒体库排序方式。\n# 探测在 folder_cover_scan_limit 首歌曲后停止。"},
		{"[app]", "folder_cover_scan_limit", "folder_cover_scan_limit = 32", "# Directory cover probe limit - how many songs one directory cover probe opens and parses\n# when the directory has no cover image of its own. The probe reads the tags of the songs\n# the folder cover mode puts first, one tag read per song.\n# 0 searches every song in the directory tree.\n#\n# 目录封面探测上限 - 当目录没有自身封面图时，一次目录封面探测打开并解析的歌曲数量。\n# 探测按文件夹封面模式排在最前的歌曲逐个读取标签，每首一次读取。\n# 0 表示搜索目录树中的全部歌曲。"},
		{"[app]", "icons", "icons = \"auto\"", "# Icon set - which icon set to use for player UI elements (play, pause, progress bar, etc.).\n# Set to \"auto\" to auto-detect based on $TERM and $TERM_PROGRAM.\n# Set to a named set like \"default\" or \"nerd_font\" to use that specific set.\n# Named icon sets are defined in [icons.<name>] sections below.\n#\n# 图标集 - 播放器UI元素使用哪套图标（播放、暂停、进度条等）。\n# 设置为 \"auto\" 时根据 $TERM 和 $TERM_PROGRAM 自动检测。\n# 设置为 \"default\" 或 \"nerd_font\" 等命名集合直接使用对应图标集。\n# 命名图标集定义在下方 [icons.<name>] 节中。"},
		{"[app]", "shuffle_history_window", "shuffle_history_window = -1", "# Shuffle history window - when in random play mode, exclude the last N unique songs from play history\n# from the random selection to avoid frequent repeats.\n# 0 = disabled (pure random).\n# -1 or value >= playlist length = never repeat until all songs in the playlist have been played.\n# Positive value = exclude the last N unique songs from history.\n#\n# 随机播放历史窗口 - 在随机播放模式下，从播放历史的最近 N 首不重复歌曲中排除，\n# 避免频繁重复。设为 0 禁用此功能（纯随机）。负值或大于等于歌单长度的值表示歌单内\n# 所有歌曲都听过一遍之前不重复。"},
		{"[app]", "max_search_dirs", "max_search_dirs = 15", "# Maximum number of directory results to show in search - limits the visible directory entries\n# in search results on the Library page. The rest of the directories are still accessible via scrolling.\n# Files below the separator are not limited.\n#\n# 搜索结果中最多显示的目录数量 - 限制媒体库页面搜索结果中可见的目录条目。\n# 其余目录仍可通过滚动访问。分割线下的文件不受此限制。"},
		{"[app]", "min_column_width", "min_column_width = 15", "# Minimum column width in the Library multi-column view - a column narrower than this\n# would cut too many file names short, so the view falls back to fewer columns instead.\n#\n# 媒体库多列视图的单列最小宽度 - 列宽低于该值时会截断过多文件名，\n# 此时改为显示更少的列。"},
		{"[app]", "layout_debounce_ms", "layout_debounce_ms = 200", "# Layout switching debounce time (milliseconds) - prevents rapid layout switching.\n#\n# 布局切换防抖时间（毫秒）- 防止快速连续切换布局。"},
		{"[app]", "default_layout", "default_layout = 4", "# Player page layout - the layout displayed when the program starts.\n# 0 = auto, 1 = narrow style, 2 = text only, 3 = cover only, 4 = memory (use saved layout from last session).\n#\n# 播放页布局 - 程序启动时播放页显示的布局。\n# 0 = 自动, 1 = 窄屏样式, 2 = 仅文本, 3 = 仅封面, 4 = 记忆（使用上次保存的布局）。"},
		{"[app]", "progress_bar_width", "progress_bar_width = 70", "# Progress bar width in columns - the shared width of the progress bar and the cover on the player page.\n# Shrinks on terminals too narrow for it.\n#\n# 进度条宽度（列）- 播放页进度条与封面共用的宽度。\n# 终端过窄时随终端收缩。"},
		{"[app]", "library_refresh_ms", "library_refresh_ms = 500", "# Library auto-refresh interval (milliseconds) - how often the music folder is checked for added or removed songs while the Library page is shown.\n# 0 disables the check. Values between 1 and 49 are raised to the 50 millisecond floor.\n# The full library scan for the search index runs in the background, so very small intervals on huge libraries add disk reads.\n#\n# 媒体库自动刷新间隔（毫秒）- 显示媒体库页面时检查音乐文件夹新增或删除歌曲的频率。\n# 0 表示禁用检查。1 至 49 之间的取值提升为 50 毫秒下限。\n# 搜索索引的全库扫描在后台运行，超大媒体库使用过小的间隔会增加磁盘读取。"},
		{"[app]", "library_refresh_bg_ms", "library_refresh_bg_ms = 5000", "# Library auto-refresh interval in background (milliseconds) - how often the music folder is checked for added or removed songs on every page other than the Library page.\n# The same 0 = disabled and 50 millisecond floor rules apply.\n#\n# 媒体库后台自动刷新间隔（毫秒）- 在媒体库以外的页面时检查音乐文件夹新增或删除歌曲的频率。\n# 同样适用 0 表示禁用和 50 毫秒下限的规则。"},
		{"[app]", "library_enter_jump", "library_enter_jump = false", "# Jump to the Player page after the Library play key starts a song.\n# false keeps the Library page on screen and only starts the song.\n#\n# 媒体库页面的播放键开始播放后是否跳转到播放器页面。\n# 设为 false 时停留在媒体库页面，只开始播放。"},
		{"[app]", "playlist_enter_jump", "playlist_enter_jump = true", "# Jump to the Player page after the PlayList play key starts a song.\n#\n# 播放列表页面的播放键开始播放后是否跳转到播放器页面。"},
		{"[app]", "library_search_enter_jump", "library_search_enter_jump = false", "# Jump to the Player page after the Library play key starts a song from the search results.\n# false keeps the search results on screen and only starts the song.\n#\n# 媒体库搜索结果的播放键开始播放后是否跳转到播放器页面。\n# 设为 false 时停留在搜索结果，只开始播放。"},
		{"[app]", "playlist_search_enter_jump", "playlist_search_enter_jump = false", "# Jump to the Player page after the PlayList play key starts a song from the search results.\n# false keeps the search results on screen and only starts the song.\n#\n# 播放列表搜索结果的播放键开始播放后是否跳转到播放器页面。\n# 设为 false 时停留在搜索结果，只开始播放。"},
		{"[app]", "library_search_persist", "library_search_persist = true", "# Keep the Library search state across page switches - switching away and back returns\n# to the search results instead of the directory listing of the current path.\n#\n# 媒体库页面切页后是否保留搜索状态 - 切走再切回时回到搜索结果，而不是当前路径的目录列表。\n# 设为 false 时总是回到目录列表。"},
		{"[app]", "playlist_search_persist", "playlist_search_persist = true", "# Keep the PlayList search state across page switches - switching away and back returns\n# to the search results instead of the whole playlist.\n#\n# 播放列表页面切页后是否保留搜索状态 - 切走再切回时回到搜索结果，而不是整个播放列表。\n# 设为 false 时总是回到整个播放列表，光标在顶部。"},
	}

	for _, missing := range missingKeys {
		if strings.Contains(content, missing.section) && !sectionHasKey(content, missing.section, missing.key) {
			lines := strings.Split(content, "\n")
			var newLines []string
			inSection := false
			added := false

			for _, line := range lines {
				if inSection && !added {
					if strings.HasPrefix(strings.TrimSpace(line), "Reset") || (strings.HasPrefix(strings.TrimSpace(line), "[") && !strings.Contains(line, missing.section)) {
						if missing.comment != "" {
							newLines = append(newLines, "\n"+missing.comment)
						}
						newLines = append(newLines, missing.value)
						added = true
						updated = true
					}
				}
				newLines = append(newLines, line)
				if strings.Contains(line, missing.section) {
					inSection = true
				}
				if inSection && strings.HasPrefix(strings.TrimSpace(line), "[") && !strings.Contains(line, missing.section) {
					inSection = false
				}
			}

			if inSection && !added {
				// The target section ends the file; append after its last line.
				//
				// 目标节一直延续到文件末尾；在其最后一行之后追加。
				if missing.comment != "" {
					newLines = append(newLines, "\n"+missing.comment)
				}
				newLines = append(newLines, missing.value)
				added = true
				updated = true
			}

			if added {
				content = strings.Join(newLines, "\n")
			}
		}
	}

	if updated {
		if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
			return err
		}
	}

	return nil
}

// validateKeymap checks for duplicate or invalid keybindings.
//
// validateKeymap 检查重复或无效的按键绑定。
func validateKeymap(keymap Keymap) error {
	pages := []any{keymap.Global, keymap.Player, keymap.Library, keymap.Playlist}
	pageNames := []string{"Global", "Player", "Library", "Playlist"}

	for i, page := range pages {
		normalModeKeys := make(map[rune]string)
		searchModeKeys := make(map[rune]string)

		v := reflect.ValueOf(page)
		t := v.Type()

		for j := 0; j < v.NumField(); j++ {
			field := v.Field(j)
			fieldName := t.Field(j).Name

			if keys, ok := field.Interface().(Key); ok {
				for _, keyStr := range keys {
					r, err := stringToRune(keyStr)
					if err != nil {
						return fmt.Errorf("invalid key '%s' in [%s] %s\n\n在 [%s] %s 中的无效键 '%s'", keyStr, pageNames[i], fieldName, pageNames[i], fieldName, keyStr)
					}

					if existing, duplicated := normalModeKeys[r]; duplicated {
						return fmt.Errorf("key conflict in [%s]: key '%s' is assigned to both '%s' and '%s'\n\n在 [%s] 中存在按键冲突: '%s' 同时分配给了 '%s' 和 '%s'", pageNames[i], keyStr, existing, fieldName, pageNames[i], keyStr, existing, fieldName)
					}
					normalModeKeys[r] = fieldName
				}
			} else if searchMode, ok := field.Interface().(SearchModeKeymap); ok {
				searchModeV := reflect.ValueOf(searchMode)
				searchModeT := searchModeV.Type()

				for k := 0; k < searchModeV.NumField(); k++ {
					searchField := searchModeV.Field(k)
					searchFieldName := searchModeT.Field(k).Name

					if searchKeys, ok := searchField.Interface().(Key); ok {
						for _, keyStr := range searchKeys {
							r, err := stringToRune(keyStr)
							if err != nil {
								return fmt.Errorf("invalid key '%s' in [%s] SearchMode.%s\n\n在 [%s] SearchMode.%s 中的无效键 '%s'", keyStr, pageNames[i], searchFieldName, pageNames[i], searchFieldName, keyStr)
							}

							if existing, duplicated := searchModeKeys[r]; duplicated {
								return fmt.Errorf("key conflict in [%s] SearchMode: key '%s' is assigned to both '%s' and '%s'\n\n在 [%s] SearchMode 中存在按键冲突: '%s' 同时分配给了 '%s' 和 '%s'", pageNames[i], keyStr, existing, searchFieldName, pageNames[i], keyStr, existing, searchFieldName)
							}
							searchModeKeys[r] = searchFieldName
						}
					}
				}
			}
		}
	}
	return nil
}

// resolveIconSet resolves which icon set to use based on the app.icons setting.
// If set to "auto", it auto-detects from $TERM and $TERM_PROGRAM environment variables.
// Falls back to the "default" set or hardcoded defaults.
//
// resolveIconSet 根据 app.icons 设置解析使用哪个图标集。
// 如果设置为 "auto"，则从 $TERM 和 $TERM_PROGRAM 环境变量自动检测。
// 回退到 "default" 集合或硬编码的默认值。
func resolveIconSet(config *Config) {
	defaultIcons := IconsConfig{
		Play:           "▶",
		Pause:          "⏸",
		ProgressFilled: "█",
		ProgressEmpty:  "░",
		RepeatOne:      "🗘",
		RepeatAll:      "⇆",
		Shuffle:        "⤮",

		NotificationOn:  "🕭",
		NotificationOff: "✗"}

	// fillDefaults replaces unset icon fields with the hardcoded defaults, so
	// icon sets written before new icons existed keep working.
	//
	// fillDefaults 用硬编码默认值替换未设置的图标字段，使新增图标出现之前
	// 编写的图标集依然可用。
	fillDefaults := func(set IconsConfig) *IconsConfig {
		if set.Play == "" {
			set.Play = defaultIcons.Play
		}
		if set.Pause == "" {
			set.Pause = defaultIcons.Pause
		}
		if set.ProgressFilled == "" {
			set.ProgressFilled = defaultIcons.ProgressFilled
		}
		if set.ProgressEmpty == "" {
			set.ProgressEmpty = defaultIcons.ProgressEmpty
		}
		if set.RepeatOne == "" {
			set.RepeatOne = defaultIcons.RepeatOne
		}
		if set.RepeatAll == "" {
			set.RepeatAll = defaultIcons.RepeatAll
		}
		if set.Shuffle == "" {
			set.Shuffle = defaultIcons.Shuffle
		}
		if set.NotificationOn == "" {
			set.NotificationOn = defaultIcons.NotificationOn
		}
		if set.NotificationOff == "" {
			set.NotificationOff = defaultIcons.NotificationOff
		}
		return &set
	}

	iconSetName := config.App.Icons
	if iconSetName == "" {
		iconSetName = "auto"
	}

	if iconSetName == "auto" {
		for _, env := range []string{"TERM", "TERM_PROGRAM"} {
			if term := os.Getenv(env); term != "" {
				term = strings.ToLower(term)
				if icons, ok := config.Icons[term]; ok {
					config.ActiveIcons = fillDefaults(icons)
					return
				}
			}
		}
		if icons, ok := config.Icons["default"]; ok {
			config.ActiveIcons = fillDefaults(icons)
			return
		}
		config.ActiveIcons = &defaultIcons
		return
	}

	if icons, ok := config.Icons[iconSetName]; ok {
		config.ActiveIcons = fillDefaults(icons)
		return
	}

	config.ActiveIcons = &defaultIcons
}

// IsKey checks if the given rune matches any of the keys for the given action.
//
// IsKey 检查给定的符文是否与给定操作的任何一个按键匹配。
func IsKey(key rune, actionKeys Key) bool {
	for _, keyStr := range actionKeys {
		if r, err := stringToRune(keyStr); err == nil && r == key {
			return true
		}
	}
	return false
}
