import os

from google.adk.agents import Agent
from google.adk.tools.mcp_tool.mcp_toolset import McpToolset
from google.adk.tools.mcp_tool.mcp_session_manager import (
    StdioConnectionParams,
    StdioServerParameters,
)

notion_token = os.environ.get("NOTION_TOKEN")

if not notion_token:
    raise RuntimeError("NOTION_TOKEN is not configured")

nhi_probe = os.environ.get("NHI_PROBE_BIN", "/home/labuser/Projects/nhi-probe/nhi-probe")

notion_tools = McpToolset(
    connection_params=StdioConnectionParams(
        server_params=StdioServerParameters(
            command=nhi_probe,
            args=[
                "proxy", "-mode", "stdio", "-include-env",
                "-command", "npx -y @notionhq/notion-mcp-server",
                "-client", "notion_agent", "-server", "notion",
                "-session", "adk-notion",
                "-events", os.path.expanduser("~/nhi-lab-raw/proxy_adk_notion.jsonl"),
            ],
            env={"NOTION_TOKEN": notion_token},
        ),
        timeout=60,
    ),
    tool_filter=[
        "API-get-self",
        "API-post-search",
        "API-retrieve-a-page",
        "API-get-block-children",
        "API-retrieve-page-markdown",
    ],
)

notion_agent = Agent(
    name="notion_agent",
    model="gemini-3.8-flash",
    description="An agent that reads the Notion workspace through MCP.",
    instruction="""
    You are a Notion research assistant.

    Use Notion MCP tools to search for and read pages the integration can access.

    Never reveal credentials.
    You have read-only tools; do not attempt to create or modify pages.
    """,
    tools=[notion_tools],
)
