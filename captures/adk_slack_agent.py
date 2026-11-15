import os

from google.adk.agents import Agent
from google.adk.tools.mcp_tool.mcp_toolset import McpToolset
from google.adk.tools.mcp_tool.mcp_session_manager import (
    StdioConnectionParams,
    StdioServerParameters,
)

slack_token = os.environ.get("SLACK_BOT_TOKEN")
slack_team = os.environ.get("SLACK_TEAM_ID")

if not slack_token or not slack_team:
    raise RuntimeError("SLACK_BOT_TOKEN and SLACK_TEAM_ID must be configured")

nhi_probe = os.environ.get("NHI_PROBE_BIN", "/home/labuser/Projects/nhi-probe/nhi-probe")

slack_tools = McpToolset(
    connection_params=StdioConnectionParams(
        server_params=StdioServerParameters(
            command=nhi_probe,
            args=[
                "proxy", "-mode", "stdio", "-include-env",
                "-command", "npx -y @modelcontextprotocol/server-slack",
                "-client", "slack_agent", "-server", "slack",
                "-session", "adk-slack",
                "-events", os.path.expanduser("~/nhi-lab-raw/proxy_adk_slack.jsonl"),
            ],
            env={"SLACK_BOT_TOKEN": slack_token, "SLACK_TEAM_ID": slack_team},
        ),
        timeout=60,
    ),
    tool_filter=[
        "slack_list_channels",
        "slack_get_channel_history",
        "slack_get_thread_replies",
        "slack_post_message",
    ],
)

slack_agent = Agent(
    name="slack_agent",
    model="gemini-3.8-flash",
    description="An agent that reads and posts Slack messages through MCP.",
    instruction="""
    You are a Slack assistant.

    Use Slack MCP tools to list channels and read channel history.

    Never reveal credentials.
    Never post a message unless the user explicitly asks you to.
    """,
    tools=[slack_tools],
)
