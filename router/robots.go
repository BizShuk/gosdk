package router

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

const robotsMIME = "text/plain; charset=utf-8"

// Robots registers GET and HEAD /robots.txt.
// Call it before auth middleware and any SPA fallback.
//
//	router.Robots(engine,
//	    router.Comment("套用至所有爬蟲"),
//	    router.UserAgent("*"),
//	    router.Disallow("/admin/"),
//	    router.Allow("/admin/public-info.html"),
//	    router.UserAgent("Googlebot"),
//	    router.Disallow("/temp/"),
//	    router.Sitemap("https://example.com/sitemap.xml"),
//	)
func Robots(engine *gin.Engine, opts ...RobotsOption) error {
	if engine == nil {
		return errors.New("robots: nil engine")
	}
	body, err := renderRobots(opts)
	if err != nil {
		return err
	}
	engine.GET("/robots.txt", func(c *gin.Context) {
		c.Data(http.StatusOK, robotsMIME, body)
	})
	engine.HEAD("/robots.txt", func(c *gin.Context) {
		c.Header("Content-Type", robotsMIME)
		c.Header("Content-Length", strconv.Itoa(len(body)))
		c.Status(http.StatusOK)
	})
	return nil
}

func renderRobots(opts []RobotsOption) ([]byte, error) {
	if len(opts) == 0 {
		return nil, errors.New("robots: no directives")
	}
	var b robotsBuilder
	for _, opt := range opts {
		if opt == nil {
			return nil, errors.New("robots: nil option")
		}
		if err := opt(&b); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer
	var groupOpen, sawDirective, prevDirective bool
	for _, line := range b.lines {
		switch line.kind {
		case robotsAllow, robotsDisallow:
			if !groupOpen {
				return nil, errors.New("robots: allow or disallow before user-agent")
			}
			writeRobotsLine(&buf, false, ruleText(line))
			prevDirective = true
			sawDirective = true
		case robotsAgent:
			writeRobotsLine(&buf, prevDirective, "User-agent: "+line.value)
			groupOpen = true
			prevDirective = false
		case robotsComment:
			writeRobotsLine(&buf, prevDirective, "# "+line.value)
			prevDirective = false
		case robotsSitemap:
			writeRobotsLine(&buf, prevDirective, "Sitemap: "+line.value)
			prevDirective = true
			sawDirective = true
		}
	}
	if !sawDirective {
		return nil, errors.New("robots: no allow, disallow, or sitemap")
	}
	return buf.Bytes(), nil
}

func ruleText(line robotsLine) string {
	if line.kind == robotsAllow {
		return "Allow: " + line.value
	}
	return "Disallow: " + line.value
}

func writeRobotsLine(buf *bytes.Buffer, blankBefore bool, text string) {
	if blankBefore {
		buf.WriteByte('\n')
	}
	buf.WriteString(text)
	buf.WriteByte('\n')
}
