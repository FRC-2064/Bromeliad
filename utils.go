package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/levifitzpatrick1/go-nt4"
)

func generateFilename(c *nt4.Client) string {
	eventName, _ := c.GetString("/FMSInfo/EventName", 0)
	if eventName == "" {
		eventName = "NA"
	}

	matchType, _ := c.GetInt("/FMSInfo/MatchType", 0)
	matchNum, _ := c.GetInt("/FMSInfo/MatchNumber", 0)

	safeEvent := cleanFileName(eventName)
	typeStr := getMatchTypeString(matchType)

	if matchNum == 0 {
		return fmt.Sprintf("NoMatch_%d.mkv", time.Now().Unix())
	}

	return fmt.Sprintf("%s_%s_M%d_%d.mkv",
		safeEvent,
		typeStr,
		matchNum,
		time.Now().Unix(),
	)
}

func isFMSAttached(controlWord int64) bool {
	return (controlWord & 0x10) != 0
}

func getMatchTypeString(typeID int64) string {
	switch typeID {
	case 2:
		return "Quals"
	case 3:
		return "Elims"
	default:
		return "Prac"
	}
}

func cleanFileName(s string) string {
	s = strings.ReplaceAll(s, " ", "_")
	s = strings.ReplaceAll(s, "/", "-")
	s = strings.ReplaceAll(s, "\\", "-")
	s = strings.ReplaceAll(s, ":", "")
	return s
}
