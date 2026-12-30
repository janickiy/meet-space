// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package authapp

import (
	"context"
	"net/netip"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// loginContext добавляет в контекст IP по правилам доверенных прокси и сведения о клиенте.
// User-Agent служит только для отображения и не удостоверяет устройство.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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

// clientVersion извлекает версию из User-Agent после указанного маркера.
//
// @Parameters:
//   - agent: строка User-Agent клиента.
//   - marker: префикс перед номером версии в User-Agent.
//   - name: отображаемое название браузера или платформы.
func clientVersion(agent, marker, name string) string {
	_, after, _ := strings.Cut(agent, marker)
	return versionedClient(after, name)
}

// versionedClient добавляет к названию клиента найденную в начале строки версию.
//
// @Parameters:
//   - after: часть User-Agent сразу после маркера версии.
//   - name: отображаемое название браузера или платформы.
func versionedClient(after, name string) string {
	if version := loginVersion.FindString(after); version != "" {
		return name + " " + strings.ReplaceAll(version, "_", ".")
	}
	return name
}

// loginBrowser определяет по User-Agent браузер и доступную версию.
//
// @Parameters:
//   - agent: строка User-Agent клиента.
func loginBrowser(agent string) string {
	// Chromium-based clients often also advertise Chrome and Safari.
	for _, product := range []struct{ marker, name string }{
		{"EdgiOS/", "Edge"}, {"EdgA/", "Edge"}, {"Edg/", "Edge"}, {"Edge/", "Edge"},
		{"YaBrowser/", "Яндекс Браузер"}, {"OPR/", "Opera"}, {"OPiOS/", "Opera"},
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

// loginPlatform определяет по User-Agent операционную систему и доступную версию.
//
// @Parameters:
//   - agent: строка User-Agent клиента.
func loginPlatform(agent string) string {
	switch {
	case strings.HasPrefix(agent, "MeetSpace-Android"):
		return clientVersion(agent, "(Android ", "Android")
	case strings.Contains(agent, "Android"):
		return clientVersion(agent, "Android ", "Android")
	case strings.Contains(agent, "iPad"):
		return clientVersion(agent, "CPU OS ", "iPadOS")
	case strings.Contains(agent, "iPhone"), strings.Contains(agent, "iPod"):
		return clientVersion(agent, "iPhone OS ", "iOS")
	case strings.Contains(agent, "MeetSpace-iOS"):
		return clientVersion(agent, "(iOS ", "iOS")
	case strings.Contains(agent, "Windows"):
		// NT 10.0 is shared by Windows 10 and 11.
		return "Windows"
	case strings.Contains(agent, "Macintosh"):
		return clientVersion(agent, "Mac OS X ", "macOS")
	case strings.Contains(agent, "CrOS"):
		// ChromeOS places the architecture between the OS and its version.
		_, after, _ := strings.Cut(agent, "CrOS ")
		_, version, _ := strings.Cut(after, " ")
		return versionedClient(version, "ChromeOS")
	case strings.Contains(agent, "Linux"):
		return "Linux"
	}
	return ""
}
