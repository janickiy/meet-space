// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package sfu

import (
	"strings"

	"github.com/janickiy/meet-space/internal/domain/media"
	"github.com/pion/sdp/v3"
)

// bundleOnlySections проверяет связи BUNDLE и возвращает секции, доступные только в группе.
//
// @Parameters:
//   - description: разобранное описание сеанса SDP для проверки.
func bundleOnlySections(description *sdp.SessionDescription) (map[*sdp.MediaDescription]bool, error) {
	sections := map[string]*sdp.MediaDescription{}
	only := map[*sdp.MediaDescription]bool{}
	for _, attr := range description.Attributes {
		if attr.Key == "bundle-only" {
			return nil, media.ErrInvalid // Этот атрибут допустим только на уровне медиасекции.
		}
	}
	for _, section := range description.MediaDescriptions {
		mid := ""
		midCount, onlyCount := 0, 0
		for _, attr := range section.Attributes {
			switch attr.Key {
			case "mid":
				midCount++
				mid = attr.Value
				if mid == "" || len(mid) > 64 || strings.ContainsAny(mid, "\r\n\x00 \t") {
					return nil, media.ErrInvalid
				}
			case "bundle-only":
				onlyCount++
				if attr.Value != "" || section.MediaName.Port.Value != 0 {
					return nil, media.ErrInvalid
				}
			}
		}
		if midCount > 1 || onlyCount > 1 || (onlyCount == 1 && midCount != 1) {
			return nil, media.ErrInvalid
		}
		if mid != "" {
			if sections[mid] != nil {
				return nil, media.ErrInvalid
			}
			sections[mid] = section
		}
		if onlyCount == 1 {
			only[section] = true
		}
	}
	grouped := map[*sdp.MediaDescription]bool{}
	for _, attr := range description.Attributes {
		if attr.Key != "group" {
			continue
		}
		fields := strings.Fields(attr.Value)
		if len(fields) == 0 || fields[0] != "BUNDLE" {
			continue
		}
		if len(fields) < 2 {
			return nil, media.ErrInvalid
		}
		anchor := sections[fields[1]]
		if anchor == nil || anchor.MediaName.Port.Value == 0 || only[anchor] {
			return nil, media.ErrInvalid
		}
		for _, mid := range fields[1:] {
			section := sections[mid]
			if section == nil || grouped[section] {
				return nil, media.ErrInvalid
			}
			grouped[section] = true
		}
	}
	for section := range only {
		if !grouped[section] {
			return nil, media.ErrInvalid
		}
	}
	return only, nil
}

// receiveVideoPreference читает настройку приёма видео из SDP. По умолчанию видео включено.
// Повторяющийся атрибут или неизвестное значение приводят к отказу в согласовании.
//
// @Parameters:
//   - description: описание сеанса с необязательным атрибутом x-meet-receive-video.
func receiveVideoPreference(description *sdp.SessionDescription) (bool, error) {
	enabled, seen := true, false
	for _, attr := range description.Attributes {
		if attr.Key != "x-meet-receive-video" {
			continue
		}
		if seen || (attr.Value != "0" && attr.Value != "1") {
			return false, media.ErrInvalid
		}
		seen = true
		enabled = attr.Value == "1"
	}
	return enabled, nil
}
