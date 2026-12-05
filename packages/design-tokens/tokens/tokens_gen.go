// Code generated from tokens.json by cmd/gen; DO NOT EDIT.

// Package tokens holds the design tokens shared by the desktop client and
// the admin web.
package tokens

// Color is an opaque sRGB color.
type Color struct{ R, G, B uint8 }

// Palette is the semantic colors of one theme.
type Palette struct {
	// Bg: page background.
	Bg Color
	// Surface: cards and panels.
	Surface Color
	// Surface2: secondary panels, table headers.
	Surface2 Color
	// Border: dividers and outlines.
	Border Color
	// Fg: body text.
	Fg Color
	// FgMuted: secondary text.
	FgMuted Color
	// Primary: primary action, in progress.
	Primary Color
	// Success: connected, passed.
	Success Color
	// Warning: warning, reconnecting, config invalid.
	Warning Color
	// Danger: failed, blocked.
	Danger Color
	// Neutral: disconnected, not tested, unsupported.
	Neutral Color
}

// Light is the light theme.
var Light = Palette{
	Bg:       Color{0xF7, 0xF8, 0xFA},
	Surface:  Color{0xFF, 0xFF, 0xFF},
	Surface2: Color{0xF0, 0xF2, 0xF5},
	Border:   Color{0xE2, 0xE5, 0xEA},
	Fg:       Color{0x14, 0x18, 0x1F},
	FgMuted:  Color{0x5B, 0x64, 0x72},
	Primary:  Color{0x25, 0x63, 0xEB},
	Success:  Color{0x15, 0x80, 0x3D},
	Warning:  Color{0xB4, 0x53, 0x09},
	Danger:   Color{0xC6, 0x28, 0x28},
	Neutral:  Color{0x6B, 0x72, 0x80},
}

// Dark is the dark theme.
var Dark = Palette{
	Bg:       Color{0x0F, 0x12, 0x16},
	Surface:  Color{0x17, 0x1B, 0x21},
	Surface2: Color{0x1F, 0x24, 0x2C},
	Border:   Color{0x2A, 0x31, 0x3B},
	Fg:       Color{0xE8, 0xEB, 0xF0},
	FgMuted:  Color{0x98, 0xA2, 0xB3},
	Primary:  Color{0x5B, 0x8D, 0xEF},
	Success:  Color{0x34, 0xC7, 0x7B},
	Warning:  Color{0xF0, 0xA9, 0x3B},
	Danger:   Color{0xF2, 0x6D, 0x6D},
	Neutral:  Color{0x87, 0x92, 0xA2},
}

// Font sizes, in device-independent pixels.
const (
	FontSizeXs   = 12
	FontSizeSm   = 13
	FontSizeBase = 14
	FontSizeMd   = 16
	FontSizeLg   = 20
	FontSizeXl   = 28
)

// Spacing steps, in device-independent pixels.
const (
	Space1 = 4
	Space2 = 8
	Space3 = 12
	Space4 = 16
	Space6 = 24
	Space8 = 32
)

// Corner radii, in device-independent pixels.
const (
	RadiusSm   = 4
	RadiusMd   = 8
	RadiusLg   = 12
	RadiusFull = 9999
)

// ClientColor is an sRGB color with an alpha from 0 (transparent) to 255
// (opaque).
type ClientColor struct{ R, G, B, A uint8 }

// ClientPalette is the desktop client's colors of one theme
// (docs/design/10-ui-ux.md section 2.2.1).
type ClientPalette struct {
	// Bg: 窗口背景（`--bg`）
	Bg ClientColor
	// BgGlow: 背景中央的径向光晕（`--bg2`）
	BgGlow ClientColor
	// BgGlowBlocked: 账号停用 / 到期整页的光晕
	BgGlowBlocked ClientColor
	// Grid: 32px 背景网格线
	Grid ClientColor
	// Nav: 导航栏
	Nav ClientColor
	// Panel: 面板、卡片底
	Panel ClientColor
	// PanelStrong: 强调面板、选中项、次级按钮
	PanelStrong ClientColor
	// Row: 表格斑马行
	Row ClientColor
	// Line: 描边、分隔线
	Line ClientColor
	// Field: 输入框（全部页面统一；登录类设计源中的浅色 `#FFFFFF` 以此为准）
	Field ClientColor
	// Menu: 下拉菜单、对话框
	Menu ClientColor
	// Card: 诊断卡
	Card ClientColor
	// Disc: 连接按钮的圆盘
	Disc ClientColor
	// Fg: 正文
	Fg ClientColor
	// Muted: 次要文字；灰色状态的文字
	Muted ClientColor
	// CardMuted: 诊断卡次要文字
	CardMuted ClientColor
	// RingIdle: "未检测"空心圆
	RingIdle ClientColor
	// Accent: 青：进行中、链接、**下行**曲线与指标（`--cyan`）
	Accent ClientColor
	// Accent2: 紫：**上行**曲线与指标（`--violet`）
	Accent2 ClientColor
	// InfoBg: 会话结束原因条底
	InfoBg ClientColor
	// Success: 已连接、通过（文字与外圈）（`--green`）
	Success ClientColor
	// Success2: 已连接外圈渐变第二色（`--green2`）
	Success2 ClientColor
	// SuccessDot: 状态点、通过徽标（`--ok`）
	SuccessDot ClientColor
	// OkBg: 通过徽标、诊断"通过"底
	OkBg ClientColor
	// Warning: 黄色外圈、横幅描边、状态点（`--warn`）
	Warning ClientColor
	// Warning2: 黄色外圈渐变第二色
	Warning2 ClientColor
	// WarningFg: 黄色状态的文字
	WarningFg ClientColor
	// WarningInk: 警告三角内的符号
	WarningInk ClientColor
	// WarningBg: 黄色横幅与问题卡底
	WarningBg ClientColor
	// Danger: 失败、有风险（文字、描边、徽标）
	Danger ClientColor
	// Danger2: 红色外圈渐变第二色
	Danger2 ClientColor
	// DangerBg: 红色横幅底、未预期直连行
	DangerBg ClientColor
	// Neutral: 未连接外圈、灰色状态点（`--gray`）
	Neutral ClientColor
	// Neutral2: 未激活的曲线与外圈底（`--gray2`）
	Neutral2 ClientColor
	// NeutralBg: 离线横幅底
	NeutralBg ClientColor
	// BadgeGlyph: 状态徽标（通过、失败、未连接点）内的符号
	BadgeGlyph ClientColor
	// Action: 主按钮（连接、登录、确认）、导航选中条、头像、开关打开时的三段渐变（设计源 `.bar`）
	Action ClientColor
	// Action2: 主按钮（连接、登录、确认）、导航选中条、头像、开关打开时的三段渐变（设计源 `.bar`）
	Action2 ClientColor
	// Action3: 主按钮（连接、登录、确认）、导航选中条、头像、开关打开时的三段渐变（设计源 `.bar`）
	Action3 ClientColor
	// ActionInk: 主按钮文字
	ActionInk ClientColor
	// Knob: 开关的圆钮
	Knob ClientColor
	// Focus: 键盘焦点环（2px，与 `bg` 对比不低于 3:1）
	Focus ClientColor
	// Overlay: 对话框遮罩
	Overlay ClientColor
	// Shadow: 对话框、下拉菜单阴影
	Shadow ClientColor
	// GlowOn: 连接按钮光晕：已连接
	GlowOn ClientColor
	// GlowBusy: 光晕：正在连接
	GlowBusy ClientColor
	// GlowWarn: 光晕：正在重连、配置已失效
	GlowWarn ClientColor
	// GlowDanger: 光晕：连接失败
	GlowDanger ClientColor
	// TrayOn: 托盘图标的状态点（托盘底色由系统决定，两种主题用同一组）
	TrayOn ClientColor
	// TrayBusy: 托盘图标的状态点（托盘底色由系统决定，两种主题用同一组）
	TrayBusy ClientColor
	// TrayDanger: 托盘图标的状态点（托盘底色由系统决定，两种主题用同一组）
	TrayDanger ClientColor
	// TrayOff: 托盘图标的状态点（托盘底色由系统决定，两种主题用同一组）
	TrayOff ClientColor
}

// ClientLight is the desktop client's light theme.
var ClientLight = ClientPalette{
	Bg:            ClientColor{0xEE, 0xF3, 0xFF, 0xFF},
	BgGlow:        ClientColor{0xE3, 0xEB, 0xFF, 0xFF},
	BgGlowBlocked: ClientColor{0xF6, 0xE7, 0xEE, 0xFF},
	Grid:          ClientColor{0x3C, 0x5A, 0xC8, 0x12},
	Nav:           ClientColor{0xFF, 0xFF, 0xFF, 0xB8},
	Panel:         ClientColor{0xFF, 0xFF, 0xFF, 0xC7},
	PanelStrong:   ClientColor{0xFF, 0xFF, 0xFF, 0xFF},
	Row:           ClientColor{0x3C, 0x5A, 0xC8, 0x08},
	Line:          ClientColor{0x3C, 0x5A, 0xC8, 0x29},
	Field:         ClientColor{0xF6, 0xF8, 0xFF, 0xFF},
	Menu:          ClientColor{0xFF, 0xFF, 0xFF, 0xFF},
	Card:          ClientColor{0xFF, 0xFF, 0xFF, 0xFF},
	Disc:          ClientColor{0xFF, 0xFF, 0xFF, 0xFF},
	Fg:            ClientColor{0x0E, 0x17, 0x36, 0xFF},
	Muted:         ClientColor{0x4A, 0x58, 0x80, 0xFF},
	CardMuted:     ClientColor{0x4A, 0x58, 0x80, 0xFF},
	RingIdle:      ClientColor{0x14, 0x18, 0x1F, 0xFF},
	Accent:        ClientColor{0x0C, 0x6E, 0x89, 0xFF},
	Accent2:       ClientColor{0x6D, 0x4A, 0xE0, 0xFF},
	InfoBg:        ClientColor{0x08, 0x91, 0xB2, 0x12},
	Success:       ClientColor{0x07, 0x75, 0x4C, 0xFF},
	Success2:      ClientColor{0x0E, 0x9F, 0x9A, 0xFF},
	SuccessDot:    ClientColor{0x12, 0xA1, 0x50, 0xFF},
	OkBg:          ClientColor{0x0B, 0x8A, 0x5A, 0x14},
	Warning:       ClientColor{0xB0, 0x7C, 0x00, 0xFF},
	Warning2:      ClientColor{0xF5, 0x9E, 0x0B, 0xFF},
	WarningFg:     ClientColor{0x8A, 0x5A, 0x00, 0xFF},
	WarningInk:    ClientColor{0x3D, 0x2C, 0x00, 0xFF},
	WarningBg:     ClientColor{0xF5, 0xB3, 0x01, 0x24},
	Danger:        ClientColor{0xB8, 0x23, 0x3A, 0xFF},
	Danger2:       ClientColor{0xE1, 0x1D, 0x48, 0xFF},
	DangerBg:      ClientColor{0xC8, 0x28, 0x3F, 0x12},
	Neutral:       ClientColor{0x6B, 0x75, 0x90, 0xFF},
	Neutral2:      ClientColor{0xB4, 0xBC, 0xCE, 0xFF},
	NeutralBg:     ClientColor{0x3C, 0x5A, 0xC8, 0x0F},
	BadgeGlyph:    ClientColor{0xFF, 0xFF, 0xFF, 0xFF},
	Action:        ClientColor{0x34, 0xE3, 0xA0, 0xFF},
	Action2:       ClientColor{0x12, 0xB8, 0xA6, 0xFF},
	Action3:       ClientColor{0x22, 0xD3, 0xEE, 0xFF},
	ActionInk:     ClientColor{0x04, 0x20, 0x1A, 0xFF},
	Knob:          ClientColor{0xFF, 0xFF, 0xFF, 0xFF},
	Focus:         ClientColor{0x0C, 0x6E, 0x89, 0xFF},
	Overlay:       ClientColor{0x0E, 0x17, 0x36, 0x61},
	Shadow:        ClientColor{0x03, 0x08, 0x1E, 0x59},
	GlowOn:        ClientColor{0x0B, 0x8A, 0x5A, 0x3D},
	GlowBusy:      ClientColor{0x08, 0x91, 0xB2, 0x2E},
	GlowWarn:      ClientColor{0xF5, 0xB3, 0x01, 0x3D},
	GlowDanger:    ClientColor{0xC8, 0x28, 0x3F, 0x2E},
	TrayOn:        ClientColor{0x22, 0xC7, 0x7A, 0xFF},
	TrayBusy:      ClientColor{0xF5, 0xB3, 0x01, 0xFF},
	TrayDanger:    ClientColor{0xE5, 0x48, 0x4D, 0xFF},
	TrayOff:       ClientColor{0x8B, 0x95, 0xAC, 0xFF},
}

// ClientDark is the desktop client's dark theme.
var ClientDark = ClientPalette{
	Bg:            ClientColor{0x07, 0x0B, 0x1A, 0xFF},
	BgGlow:        ClientColor{0x0C, 0x13, 0x30, 0xFF},
	BgGlowBlocked: ClientColor{0x1A, 0x0F, 0x24, 0xFF},
	Grid:          ClientColor{0x78, 0x8C, 0xFF, 0x12},
	Nav:           ClientColor{0x08, 0x0D, 0x20, 0xFF},
	Panel:         ClientColor{0x94, 0xA3, 0xFF, 0x0F},
	PanelStrong:   ClientColor{0x94, 0xA3, 0xFF, 0x1A},
	Row:           ClientColor{0x94, 0xA3, 0xFF, 0x0A},
	Line:          ClientColor{0x94, 0xA3, 0xFF, 0x29},
	Field:         ClientColor{0x0A, 0x10, 0x26, 0xFF},
	Menu:          ClientColor{0x11, 0x1A, 0x3A, 0xFF},
	Card:          ClientColor{0x16, 0x20, 0x4A, 0xFF},
	Disc:          ClientColor{0x0A, 0x10, 0x26, 0xFF},
	Fg:            ClientColor{0xEA, 0xF0, 0xFF, 0xFF},
	Muted:         ClientColor{0x9A, 0xA6, 0xC8, 0xFF},
	CardMuted:     ClientColor{0xA9, 0xB4, 0xD6, 0xFF},
	RingIdle:      ClientColor{0xDC, 0xE3, 0xF7, 0xFF},
	Accent:        ClientColor{0x22, 0xD3, 0xEE, 0xFF},
	Accent2:       ClientColor{0xA7, 0x8B, 0xFA, 0xFF},
	InfoBg:        ClientColor{0x22, 0xD3, 0xEE, 0x14},
	Success:       ClientColor{0x34, 0xE3, 0xA0, 0xFF},
	Success2:      ClientColor{0x12, 0xB8, 0xA6, 0xFF},
	SuccessDot:    ClientColor{0x22, 0xC7, 0x7A, 0xFF},
	OkBg:          ClientColor{0x34, 0xE3, 0xA0, 0x1A},
	Warning:       ClientColor{0xFF, 0xC5, 0x3D, 0xFF},
	Warning2:      ClientColor{0xF5, 0x9E, 0x0B, 0xFF},
	WarningFg:     ClientColor{0xFF, 0xC5, 0x3D, 0xFF},
	WarningInk:    ClientColor{0x3D, 0x2C, 0x00, 0xFF},
	WarningBg:     ClientColor{0xFF, 0xC5, 0x3D, 0x1A},
	Danger:        ClientColor{0xFF, 0x6B, 0x81, 0xFF},
	Danger2:       ClientColor{0xE1, 0x1D, 0x48, 0xFF},
	DangerBg:      ClientColor{0xFF, 0x6B, 0x81, 0x1A},
	Neutral:       ClientColor{0x7C, 0x87, 0x9F, 0xFF},
	Neutral2:      ClientColor{0x4A, 0x54, 0x70, 0xFF},
	NeutralBg:     ClientColor{0x94, 0xA3, 0xFF, 0x14},
	BadgeGlyph:    ClientColor{0x04, 0x20, 0x1A, 0xFF},
	Action:        ClientColor{0x34, 0xE3, 0xA0, 0xFF},
	Action2:       ClientColor{0x12, 0xB8, 0xA6, 0xFF},
	Action3:       ClientColor{0x22, 0xD3, 0xEE, 0xFF},
	ActionInk:     ClientColor{0x04, 0x20, 0x1A, 0xFF},
	Knob:          ClientColor{0xFF, 0xFF, 0xFF, 0xFF},
	Focus:         ClientColor{0x22, 0xD3, 0xEE, 0xFF},
	Overlay:       ClientColor{0x03, 0x06, 0x12, 0xA8},
	Shadow:        ClientColor{0x03, 0x08, 0x1E, 0x73},
	GlowOn:        ClientColor{0x34, 0xE3, 0xA0, 0x4D},
	GlowBusy:      ClientColor{0x22, 0xD3, 0xEE, 0x38},
	GlowWarn:      ClientColor{0xFF, 0xC5, 0x3D, 0x42},
	GlowDanger:    ClientColor{0xFF, 0x6B, 0x81, 0x42},
	TrayOn:        ClientColor{0x22, 0xC7, 0x7A, 0xFF},
	TrayBusy:      ClientColor{0xF5, 0xB3, 0x01, 0xFF},
	TrayDanger:    ClientColor{0xE5, 0x48, 0x4D, 0xFF},
	TrayOff:       ClientColor{0x8B, 0x95, 0xAC, 0xFF},
}

// The desktop client's font sizes, in device-independent pixels.
const (
	ClientFontSize11 = 11
	ClientFontSize12 = 12
	ClientFontSize13 = 13
	ClientFontSize14 = 14
	ClientFontSize15 = 15
	ClientFontSize16 = 16
	ClientFontSize18 = 18
	ClientFontSize19 = 19
	ClientFontSize20 = 20
	ClientFontSize22 = 22
	ClientFontSize26 = 26
	ClientFontSize30 = 30
	ClientFontSize34 = 34
	ClientFontSize42 = 42
)

// The desktop client's spacing steps, in device-independent pixels.
const (
	ClientSpace4  = 4
	ClientSpace6  = 6
	ClientSpace8  = 8
	ClientSpace10 = 10
	ClientSpace12 = 12
	ClientSpace14 = 14
	ClientSpace16 = 16
	ClientSpace18 = 18
	ClientSpace20 = 20
	ClientSpace24 = 24
	ClientSpace28 = 28
	ClientSpace32 = 32
	ClientSpace56 = 56
	ClientSpace72 = 72
)

// The desktop client's corner radii, in device-independent pixels.
const (
	ClientRadius4    = 4
	ClientRadius6    = 6
	ClientRadius8    = 8
	ClientRadius10   = 10
	ClientRadius12   = 12
	ClientRadius14   = 14
	ClientRadius16   = 16
	ClientRadiusFull = 9999
)
