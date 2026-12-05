// Package sysproxy reads, sets and restores the system proxy on each
// platform (GNOME, KDE, Windows WinINet, macOS networksetup) for
// packages/clientcore. The GNOME backend requires the gsettings and dconf
// command-line tools on PATH. See docs/plan/M3c-plan.md section 3.1.
package sysproxy
