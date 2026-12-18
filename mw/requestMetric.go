package mw

import (
	"log/slog"
	"strconv"
	"time"

	"github.com/bizshuk/gosdk/v2/metric"
	"github.com/gin-gonic/gin"
)

// HTTP_REQUEST_METRIC is one sample per finished HTTP request.
const HTTP_REQUEST_METRIC = "http_requests"

// RequestMetric returns middleware a service installs at startup:
//
//	r.Use(mw.RequestMetric(model.APP_NAME))
//
// After the handler finishes it emits http_requests{service,method,route,status}.
// route is the matched template, or "unmatched". The raw URL, query string,
// and Authorization header are not labels. A send failure is logged and does
// not change the response.
func RequestMetric(service string) gin.HandlerFunc {
	return requestMetric(service, metric.Send[metric.Metric])
}

func requestMetric(service string, send func([]metric.Metric) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		err := send([]metric.Metric{{
			Name:      HTTP_REQUEST_METRIC,
			Timestamp: time.Now().Unix(),
			Value:     1,
			Tags: map[string]string{
				"service": service,
				"method":  c.Request.Method,
				"route":   route,
				"status":  strconv.Itoa(c.Writer.Status()),
			},
		}})
		if err != nil {
			slog.Debug("request metric send failed", "service", service, "err", err)
		}
	}
}
