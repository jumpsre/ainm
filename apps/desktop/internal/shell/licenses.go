package shell

import (
	"sort"
	"strings"

	"github.com/jumpsre/ainm/apps/desktop/internal/ui"
)

// MihomoSource is where the source of the shipped kernel version is (GPL-3.0).
const MihomoSource = "https://github.com/MetaCubeX/mihomo/tree/" + KernelVersion

// licenseList is the about page's list (10-ui-ux 3.8).
func licenseList() []ui.License {
	return []ui.License{
		{Name: "Mihomo " + KernelVersion, License: "GPL-3.0", Note: "Distributed unmodified, as a separate program / 作为未修改的独立程序随客户端分发", Source: MihomoSource},
		{Name: "Lucide", License: "ISC"},
		{Name: "Go modules / 其他依赖", License: "BSD, MIT, Apache-2.0", Note: "THIRD_PARTY.txt"},
	}
}

// licenseText is every shipped license text, the kernel's first.
func licenseText(a Assets) string {
	var names []string
	for n := range a.Licenses {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		rank := func(n string) int {
			switch {
			case strings.HasPrefix(n, "mihomo"):
				return 0
			case strings.HasPrefix(n, "GPL"):
				return 1
			case strings.HasPrefix(n, "lucide"):
				return 2
			}
			return 3
		}
		if rank(names[i]) != rank(names[j]) {
			return rank(names[i]) < rank(names[j])
		}
		return names[i] < names[j]
	})
	var b strings.Builder
	for _, n := range names {
		b.WriteString("==== " + n + " ====\n\n")
		b.WriteString(a.Licenses[n])
		b.WriteString("\n\n")
	}
	return b.String()
}
