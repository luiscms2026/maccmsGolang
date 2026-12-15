package client

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// newLoopbackMCPServer 启动一个使用真实 streamable-http 协议、随机回环端口的
// 隔离 MCP 服务夹具，注册 currentTime/getNickname 两个工具，供客户端测试使用。
func newLoopbackMCPServer(t *testing.T) *httptest.Server {
	t.Helper()

	mcpServer := server.NewMCPServer("gin-vue-admin MCP服务", "1.0.0")

	mcpServer.AddTool(
		mcp.NewTool("currentTime",
			mcp.WithDescription("获取当前时间"),
			mcp.WithString("timezone", mcp.Description("时区"), mcp.Required()),
		),
		func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("2026-01-01 00:00:00 UTC+8"), nil
		},
	)

	mcpServer.AddTool(
		mcp.NewTool("getNickname",
			mcp.WithDescription("根据用户名获取昵称"),
			mcp.WithString("username", mcp.Description("用户名"), mcp.Required()),
		),
		func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("管理员"), nil
		},
	)

	ts := server.NewTestStreamableHTTPServer(mcpServer)
	t.Cleanup(ts.Close)
	return ts
}

// 测试 MCP 客户端连接
func TestMcpClientConnection(t *testing.T) {
	ts := newLoopbackMCPServer(t)

	c, err := NewClient(ts.URL+"/sse", "test-client", "1.0.0", "gin-vue-admin MCP服务")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
}

func TestTools(t *testing.T) {
	t.Run("currentTime", func(t *testing.T) {
		ts := newLoopbackMCPServer(t)

		c, err := NewClient(ts.URL+"/sse", "test-client", "1.0.0", "gin-vue-admin MCP服务")
		if err != nil {
			t.Fatalf("Failed to create client: %v", err)
		}
		defer c.Close()
		ctx := context.Background()

		request := mcp.CallToolRequest{}
		request.Params.Name = "currentTime"
		request.Params.Arguments = map[string]interface{}{
			"timezone": "UTC+8",
		}

		result, err := c.CallTool(ctx, request)
		if err != nil {
			t.Fatalf("方法调用错误: %v", err)
		}

		if len(result.Content) != 1 {
			t.Fatalf("expected one result, got %d", len(result.Content))
		}
		if content, ok := result.Content[0].(mcp.TextContent); !ok || content.Text != "2026-01-01 00:00:00 UTC+8" {
			t.Errorf("unexpected currentTime response: %v", result.Content)
		}
	})

	t.Run("getNickname", func(t *testing.T) {
		ts := newLoopbackMCPServer(t)

		c, err := NewClient(ts.URL+"/sse", "test-client", "1.0.0", "gin-vue-admin MCP服务")
		if err != nil {
			t.Fatalf("Failed to create client: %v", err)
		}
		defer c.Close()
		ctx := context.Background()

		// Initialize
		initRequest := mcp.InitializeRequest{}
		initRequest.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		initRequest.Params.ClientInfo = mcp.Implementation{
			Name:    "test-client",
			Version: "1.0.0",
		}

		_, err = c.Initialize(ctx, initRequest)
		if err != nil {
			t.Fatalf("初始化失败: %v", err)
		}

		request := mcp.CallToolRequest{}
		request.Params.Name = "getNickname"
		request.Params.Arguments = map[string]interface{}{
			"username": "admin",
		}

		result, err := c.CallTool(ctx, request)
		if err != nil {
			t.Fatalf("方法调用错误: %v", err)
		}

		if len(result.Content) != 1 {
			t.Fatalf("expected one result, got %d", len(result.Content))
		}
		if content, ok := result.Content[0].(mcp.TextContent); !ok || content.Text != "管理员" {
			t.Errorf("unexpected getNickname response: %v", result.Content)
		}
	})
}

func TestGetTools(t *testing.T) {
	ts := newLoopbackMCPServer(t)

	c, err := NewClient(ts.URL+"/sse", "test-client", "1.0.0", "gin-vue-admin MCP服务")
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer c.Close()
	ctx := context.Background()

	toolsRequest := mcp.ListToolsRequest{}

	toolListResult, err := c.ListTools(ctx, toolsRequest)
	if err != nil {
		t.Fatalf("获取工具列表失败: %v", err)
	}
	if len(toolListResult.Tools) != 2 {
		t.Fatalf("expected both registered tools, got %d", len(toolListResult.Tools))
	}
	for i := range toolListResult.Tools {
		tool := toolListResult.Tools[i]
		fmt.Printf("工具名称: %s\n", tool.Name)
		fmt.Printf("工具描述: %s\n", tool.Description)

		// 打印参数信息
		if tool.InputSchema.Properties != nil {
			fmt.Println("参数列表:")
			for paramName, prop := range tool.InputSchema.Properties {
				required := "否"
				// 检查参数是否在必填列表中
				for _, reqField := range tool.InputSchema.Required {
					if reqField == paramName {
						required = "是"
						break
					}
				}
				fmt.Printf("  - %s (类型: %s, 描述: %s, 必填: %s)\n",
					paramName, prop.(map[string]any)["type"], prop.(map[string]any)["description"], required)
			}
		} else {
			fmt.Println("该工具没有参数")
		}
		fmt.Println("-------------------")
	}
}
