package ui

// Element keys of docs/design/10-ui-ux.md section 3.11: the end-to-end
// test finds the elements by these keys (it uses the same strings).
const (
	KeyBanner             = "console.banner"
	KeyBannerAction       = "console.banner.action"
	KeyBlockedExport      = "blocked.export"
	KeyBlockedLogout      = "blocked.logout"
	KeyBlockedReason      = "blocked.reason"
	KeyBlockedTitle       = "blocked.title"
	KeyConnect            = "console.connect"
	KeyDiagRerun          = "diag.rerun"
	KeyDiagVerdict        = "diag.verdict"
	KeyHeaderVerdict      = "header.verdict"
	KeyHelperAction       = "settings.helper.action"
	KeyHelperInstall      = "settings.helper.install"
	KeyHelperRemove       = "settings.helper.remove"
	KeyHelperStatus       = "settings.helper.status"
	KeyMethod             = "console.method"
	KeyMethodSystemProxy  = "settings.method.system_proxy"
	KeyMethodTUN          = "settings.method.tun"
	KeyEgress             = "console.egress"
	KeyEnv                = "console.env"
	KeyExportOpen         = "export.open"
	KeyExportSave         = "export.save"
	KeyLoginAdvanced      = "login.advanced"
	KeyLoginEnded         = "login.ended"
	KeyLoginError         = "login.error"
	KeyLoginPassword      = "login.password"
	KeyLoginRemember      = "login.remember"
	KeyLoginServer        = "login.server"
	KeyLoginServerApply   = "login.server.apply"
	KeyLoginServerBuiltin = "login.server.builtin"
	KeyLoginSubmit        = "login.submit"
	KeyLoginUser          = "login.user"
	KeyPasswordCurrent    = "password.current"
	KeyPasswordNext       = "password.next"
	KeyPasswordRepeat     = "password.repeat"
	KeyPasswordSubmit     = "password.submit"
	KeyPort               = "console.port"
	KeySelector           = "console.selector"
	KeySettingsLanguage   = "settings.language"
	KeySettingsMethod     = "settings.method"
	KeySettingsSysProxy   = "settings.sysproxy"
	KeySettingsTheme      = "settings.theme"
	KeyState              = "console.state"
	KeySwitchCancel       = "switch.cancel"
	KeySwitchConfirm      = "switch.confirm"
	KeySysProxy           = "console.sysproxy"
	KeyTrustCancel        = "trust.cancel"
	KeyTrustConfirm       = "trust.confirm"
	KeyTrustFingerprints  = "trust.fingerprints"
	KeyUserLogout         = "user.logout"
	KeyUserMenu           = "user.menu"
)

// Keys made of a prefix and an ID or page.
const (
	KeySelectorItem = "console.selector.item." // + allocation ID
	KeyCard         = "console.card."          // + check kind
	KeyNav          = "nav."                   // + page
)
