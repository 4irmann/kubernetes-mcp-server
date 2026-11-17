package mcp

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/containers/kubernetes-mcp-server/internal/test"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/suite"
)

// podsLogFilterLog mixes short lines with one long line, like database logs
// that contain full statements.
var podsLogFilterLog = "2026-11-17 INFO started\n" +
	"2026-11-17 ERROR connection refused\n" +
	"2026-11-17 INFO duration: 1200 ms statement: " + strings.Repeat("x", 500) + "\n" +
	"2026-11-17 error lower case\n"

type PodsLogFilterSuite struct {
	BaseMcpSuite
	mockServer *test.MockServer
	mu         sync.Mutex
	lastQuery  url.Values
}

func (s *PodsLogFilterSuite) SetupTest() {
	s.BaseMcpSuite.SetupTest()
	s.mockServer = test.NewMockServer()
	s.mockServer.Handle(test.NewDiscoveryClientHandler())
	s.mockServer.Handle(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v1/namespaces/ns-1/pods/db":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"apiVersion": "v1",
				"kind": "Pod",
				"metadata": {"name": "db", "namespace": "ns-1"},
				"spec": {"containers": [{"name": "postgres", "image": "postgres"}]}
			}`))
		case "/api/v1/namespaces/ns-1/pods/db/log":
			s.mu.Lock()
			s.lastQuery = req.URL.Query()
			s.mu.Unlock()
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(podsLogFilterLog))
		}
	}))
	s.Cfg.KubeConfig.SetForTest(s.mockServer.KubeconfigFile(s.T()))
}

func (s *PodsLogFilterSuite) TearDownTest() {
	s.BaseMcpSuite.TearDownTest()
	if s.mockServer != nil {
		s.mockServer.Close()
	}
}

func (s *PodsLogFilterSuite) query() url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastQuery
}

func (s *PodsLogFilterSuite) callPodsLog(args map[string]interface{}) *mcp.CallToolResult {
	args["namespace"] = "ns-1"
	args["name"] = "db"
	toolResult, err := s.CallTool("pods_log", args)
	s.Require().NoError(err)
	s.Require().NotNil(toolResult)
	return toolResult
}

func (s *PodsLogFilterSuite) TestPodsLogSince() {
	s.InitMcpClient()
	s.Run("pods_log(since=4h) sends sinceSeconds and no default tail", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"since": "4h"})
		s.False(toolResult.IsError, "call tool failed: %v", toolResult.Content)
		s.Equal("14400", s.query().Get("sinceSeconds"))
		s.False(s.query().Has("tailLines"), "since without tail must read the whole window")
	})
	s.Run("pods_log(since=90s, tail=10) sends both", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"since": "90s", "tail": 10})
		s.False(toolResult.IsError)
		s.Equal("90", s.query().Get("sinceSeconds"))
		s.Equal("10", s.query().Get("tailLines"))
	})
	s.Run("pods_log(since=1500ms) rounds up to whole seconds", func() {
		s.callPodsLog(map[string]interface{}{"since": "1500ms"})
		s.Equal("2", s.query().Get("sinceSeconds"))
	})
	s.Run("pods_log without since keeps the default tail", func() {
		s.callPodsLog(map[string]interface{}{})
		s.Equal("100", s.query().Get("tailLines"))
		s.False(s.query().Has("sinceSeconds"))
	})
	for _, invalid := range []string{"4 hours", "1d", "-5m", "0s"} {
		s.Run("pods_log(since="+invalid+") returns error", func() {
			toolResult := s.callPodsLog(map[string]interface{}{"since": invalid})
			s.True(toolResult.IsError)
			s.Contains(toolResult.Content[0].(*mcp.TextContent).Text, "since must be a positive duration like 30s, 15m or 4h")
		})
	}
}

func (s *PodsLogFilterSuite) TestPodsLogPattern() {
	s.InitMcpClient()
	s.Run("pods_log(pattern=ERROR) keeps matching lines only", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"pattern": "ERROR"})
		s.False(toolResult.IsError)
		s.Equal("2026-11-17 ERROR connection refused\n", toolResult.Content[0].(*mcp.TextContent).Text)
	})
	s.Run("pods_log(pattern=(?i)error) ignores case", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"pattern": "(?i)error"})
		s.Equal("2026-11-17 ERROR connection refused\n2026-11-17 error lower case\n",
			toolResult.Content[0].(*mcp.TextContent).Text)
	})
	s.Run("pods_log(pattern) without match says so", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"pattern": "PANIC"})
		s.False(toolResult.IsError)
		s.Equal(`No log lines of pod db in namespace ns-1 match pattern "PANIC"`, toolResult.Content[0].(*mcp.TextContent).Text)
	})
	s.Run("pods_log(pattern) with invalid regular expression returns error", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"pattern": "error("})
		s.True(toolResult.IsError)
		s.Contains(toolResult.Content[0].(*mcp.TextContent).Text, "failed to get pod log: invalid pattern")
	})
}

func (s *PodsLogFilterSuite) TestPodsLogMaxLineLength() {
	s.InitMcpClient()
	s.Run("pods_log(max_line_length=40) cuts long lines and states the removed bytes", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"pattern": "duration", "max_line_length": 40})
		s.False(toolResult.IsError)
		line := "2026-11-17 INFO duration: 1200 ms statement: " + strings.Repeat("x", 500)
		s.Equal(fmt.Sprintf("%s... [%d bytes truncated]\n", line[:40], len(line)-40), toolResult.Content[0].(*mcp.TextContent).Text)
	})
	s.Run("pods_log(max_line_length=100) leaves short lines alone", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"pattern": "started", "max_line_length": 100})
		s.Equal("2026-11-17 INFO started\n", toolResult.Content[0].(*mcp.TextContent).Text)
	})
	s.Run("pods_log(max_line_length=-1) returns error", func() {
		toolResult := s.callPodsLog(map[string]interface{}{"max_line_length": -1})
		s.True(toolResult.IsError)
	})
}

func TestPodsLogFilter(t *testing.T) {
	suite.Run(t, new(PodsLogFilterSuite))
}
