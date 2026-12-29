package authapp

import (
	"context"
	"net/netip"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// Use the same trusted-proxy policy as rate limiting. The UA only supplies
// display hints and never identifies or authenticates an E2EE device.
func loginContext(c *gin.Context) context.Context {
	ctx := c.Request.Context()
	ip, err := netip.ParseAddr(c.ClientIP())
	if err != nil || ip.Zone() != "" {
		return ctx
	}
	agent := c.Request.UserAgent()
	agent = agent[:min(len(agent), 1024)]
	return users.WithLoginClient(ctx, users.LoginClient{
		IP:       ip.Unmap().String(),
		Browser:  loginBrowser(agent),
		Platform: loginPlatform(agent),
	})
}

var loginVersion = regexp.MustCompile(`^[0-9]{1,6}([._][0-9]{1,6}){0,4}`)

func clientVersion(agent, marker, name string) string {
	_, after, _ := strings.Cut(agent, marker)
	if version := loginVersion.FindString(after); version != "" {
		return name + " " + strings.ReplaceAll(version, "_", ".")
	}
	return name
}

func loginBrowser(agent string) string {
	// Chromium-based clients often also advertise Chrome and Safari.
	for _, product := range []struct{ marker, name string }{
		{"EdgiOS/", "Edge"}, {"EdgA/", "Edge"}, {"Edg/", "Edge"},
		{"YaBrowser/", "Яндекс Браузер"}, {"OPR/", "Opera"},
		{"SamsungBrowser/", "Samsung Internet"}, {"Electron/", "Electron"},
		{"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"}, {"CriOS/", "Chrome"},
		{"Chromium/", "Chromium"}, {"Chrome/", "Chrome"},
	} {
		if strings.Contains(agent, product.marker) {
			return clientVersion(agent, product.marker, product.name)
		}
	}
	if strings.Contains(agent, "Safari/") {
		return clientVersion(agent, "Version/", "Safari")
	}
	return ""
}

func loginPlatform(agent string) string {
	switch {
	case strings.Contains(agent, "Android"):
		return clientVersion(agent, "Android ", "Android")
	case strings.Contains(agent, "iPad"):
		return clientVersion(agent, "CPU OS ", "iPadOS")
	case strings.Contains(agent, "iPhone"), strings.Contains(agent, "iPod"):
		return clientVersion(agent, "iPhone OS ", "iOS")
	case strings.Contains(agent, "Windows"):
		// NT 10.0 is shared by Windows 10 and 11.
		return "Windows"
	case strings.Contains(agent, "Macintosh"):
		return clientVersion(agent, "Mac OS X ", "macOS")
	case strings.Contains(agent, "CrOS"):
		return "ChromeOS"
	case strings.Contains(agent, "Linux"):
		return "Linux"
	}
	return ""
}
