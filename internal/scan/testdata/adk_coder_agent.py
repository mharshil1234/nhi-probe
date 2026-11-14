
import os

from google.adk.agents import Agent
from google.adk.tools.mcp_tool.mcp_toolset import McpToolset
from google.adk.tools.mcp_tool.mcp_session_manager import (
    StreamableHTTPConnectionParams,
)

github_token = os.environ.get("GITHUB_PAT_CODER")

if not github_token:
    raise RuntimeError("GITHUB_PAT_CODER is not configured")

github_tools = McpToolset(
    connection_params=StreamableHTTPConnectionParams(
        url="https://api.githubcopilot.com/mcp/",
        headers={
            "Authorization": f"Bearer {github_token}"
        },
        timeout=30,
    ),
    tool_filter=[
        "get_me",
        "list_issues",
        "issue_read",
        "issue_write",
        "add_issue_comment",
    ],
)

coder_agent = Agent(
    name="coder_agent",
    model="gemini-3.8-flash",
    description="An agent that interacts with GitHub through MCP.",
    instruction="""
    You are a GitHub coding assistant.

    Target repository:
    octocat-lab/nhi-lab-demo

    Use GitHub MCP tools to inspect and manage issues.

    Never reveal credentials.
    Never perform write operations unless explicitly requested.
    """,
    tools=[github_tools],
)
