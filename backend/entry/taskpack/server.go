package taskpack

import (
	"context"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server is an MCP server offering a task what it may do with its package:
// list_sources, query and read_document.
func (e *Env) Server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "taskpack", Version: "v1"}, nil)
	text := func(out string, err error) (*mcp.CallToolResult, any, error) {
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil, nil
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_sources",
		Description: "列出任务包里本任务能用的数据源（每个数据源是一张表，含字段和类型）、计算配额、任务参数和可读的文档。先用它了解有哪些数据。",
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return text(e.Sources(), nil)
	})
	type queryIn struct {
		SQL string `json:"sql" jsonschema:"一条只读的 SQLite 查询，比如 SELECT 或 WITH"`
	}
	c := e.pkg.Compute
	mcp.AddTool(s, &mcp.Tool{
		Name: "query",
		Description: fmt.Sprintf("在任务包的数据上执行一条只读 SQL（SQLite 语法），只能读本任务被授权的数据源，返回制表符分隔的结果。"+
			"最多返回 %d 行、%d 字节，并告诉你一共有多少行；数据很大，请在 SQL 里聚合、过滤，只把需要的结果带回来。"+
			"每条查询限时 %d 秒，本任务一共可以查询 %d 次。", c.MaxRows, c.MaxResultBytes, c.QueryTimeoutSeconds, c.MaxQueries),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in queryIn) (*mcp.CallToolResult, any, error) {
		return text(e.Query(ctx, in.SQL))
	})
	type documentIn struct {
		Name string `json:"name" jsonschema:"文档名，见 list_sources"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "read_document",
		Description: "读取任务包里的一份文档，比如业务手册或某张表的字段说明。题目里的术语以文档为准。",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in documentIn) (*mcp.CallToolResult, any, error) {
		return text(e.Document(in.Name))
	})
	return s
}

// Serve opens the package in dir for task, and serves its tools over MCP on
// in and out, until in ends or ctx is done.
func Serve(ctx context.Context, dir string, task Task, in io.ReadCloser, out io.WriteCloser) error {
	env, err := Open(ctx, dir, task)
	if err != nil {
		return err
	}
	defer env.Close()
	return env.Server().Run(ctx, &mcp.IOTransport{Reader: in, Writer: out})
}
