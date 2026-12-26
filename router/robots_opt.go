package router

import (
	"errors"
	"net/url"
	"strings"
)

// RobotsOption is one robots.txt line, applied in order by Robots.
type RobotsOption func(*robotsBuilder) error

type robotsKind int

const (
	robotsComment robotsKind = iota
	robotsAgent
	robotsDisallow
	robotsAllow
	robotsSitemap
)

type robotsLine struct {
	kind  robotsKind
	value string
}

type robotsBuilder struct {
	lines []robotsLine
}

// UserAgent starts a group. Allow and Disallow after it apply to this agent
// until the next UserAgent.
func UserAgent(name string) RobotsOption {
	return robotsValue(robotsAgent, name, "user-agent")
}

// Disallow adds a Disallow line to the current user-agent group.
func Disallow(path string) RobotsOption {
	return robotsValue(robotsDisallow, path, "disallow path")
}

// Allow adds an Allow line to the current user-agent group.
func Allow(path string) RobotsOption {
	return robotsValue(robotsAllow, path, "allow path")
}

// Sitemap adds a Sitemap line. loc must be an absolute http or https URL.
func Sitemap(loc string) RobotsOption {
	return func(b *robotsBuilder) error {
		loc = strings.TrimSpace(loc)
		u, err := url.Parse(loc)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(loc, "\r\n") {
			return errors.New("robots: sitemap must be an absolute http(s) url")
		}
		b.lines = append(b.lines, robotsLine{kind: robotsSitemap, value: loc})
		return nil
	}
}

// Comment adds a # line. A leading # is optional.
func Comment(text string) RobotsOption {
	return func(b *robotsBuilder) error {
		text = strings.TrimSpace(text)
		text = strings.TrimPrefix(text, "#")
		text = strings.TrimSpace(text)
		if text == "" || strings.ContainsAny(text, "\r\n") {
			return errors.New("robots: comment is empty")
		}
		b.lines = append(b.lines, robotsLine{kind: robotsComment, value: text})
		return nil
	}
}

func robotsValue(kind robotsKind, value, what string) RobotsOption {
	return func(b *robotsBuilder) error {
		value = strings.TrimSpace(value)
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return errors.New("robots: " + what + " is empty")
		}
		b.lines = append(b.lines, robotsLine{kind: kind, value: value})
		return nil
	}
}
