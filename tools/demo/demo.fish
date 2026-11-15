set -g NHI_REPO (realpath (dirname (status filename))/../..)
set -q NHI_RAW; or set -g NHI_RAW $HOME/nhi-lab-raw
set -g TR captures/adk_trace.json,captures/adk_trace_nov15_github.json,captures/adk_trace_nov15_notion.json,captures/adk_trace_nov15_slack1.json,captures/adk_trace_nov15_slack2.json,captures/adk_trace_nov15_slack3.json
set -g PX captures/proxy_adk.jsonl,captures/proxy_adk_notion.jsonl,captures/proxy_adk_slack.jsonl,captures/proxy_codex_github.jsonl,captures/proxy_codex_notion.jsonl,captures/proxy_codex_slack.jsonl
set -g AS captures/adk_coder_agent.py,captures/adk_notion_agent.py,captures/adk_slack_agent.py

function _build
    test -x $NHI_REPO/nhi-probe; or go build -C $NHI_REPO -o nhi-probe ./cmd/nhi-probe
    test -x /tmp/nhi-replay; or go build -C $NHI_REPO -o /tmp/nhi-replay ./tools/replay
end

function _show
    set_color --bold cyan
    echo "\$ $argv"
    set_color normal
end

function demo_scan
    cd $NHI_REPO
    _build
    _show "./nhi-probe scan -codex-config captures/codex_config.toml -adk-source $AS"
    ./nhi-probe scan -codex-config captures/codex_config.toml -adk-source $AS
end

function demo_trace
    cd $NHI_REPO
    _build
    _show "./nhi-probe trace -codex-session captures/codex_session.jsonl -adk-trace <6 Cloud Trace exports> -proxy-events <6 proxy logs> -codex-config captures/codex_config.toml -adk-source <3 ADK agents> | highlights"
    ./nhi-probe trace -codex-session captures/codex_session.jsonl -adk-trace $TR -proxy-events $PX \
        -codex-config captures/codex_config.toml -adk-source $AS 2>&1 | highlights
end

function highlights
    grep -E '^NHI|fp:a67b34875d4a +coder_agent +direct|fp:979b495122b7 +coder_agent +direct|codex +implicit .*search_issues|root_agent +delegated .*slack_post_message|^RISK|^token_passthrough|^unwired_nhi|^reconciled|edge\(s\)'
end

function demo_live
    cd $NHI_REPO
    _build
    set -l raw (string replace -- $HOME '~' $NHI_RAW)
    _show "./nhi-probe trace -proxy-events $raw/demo_adk.jsonl,$raw/demo_codex.jsonl -adk-source captures/adk_coder_agent.py -codex-config captures/codex_config.toml"
    ./nhi-probe trace -proxy-events $NHI_RAW/demo_adk.jsonl,$NHI_RAW/demo_codex.jsonl \
        -adk-source captures/adk_coder_agent.py -codex-config captures/codex_config.toml
end

function demo_ctrlc
    cd $NHI_REPO
    _build
    pkill -x nhi-replay
    rm -f /tmp/nhi-demo.fifo
    mkfifo /tmp/nhi-demo.fifo
    _show "/tmp/nhi-replay -codex-session captures/codex_session.jsonl -adk-trace captures/adk_trace.json -out /tmp/nhi-demo.fifo -events 10000000 -sessions 10000 &"
    /tmp/nhi-replay -codex-session captures/codex_session.jsonl -adk-trace captures/adk_trace.json \
        -out /tmp/nhi-demo.fifo -events 10000000 -sessions 10000 &
    _show "./nhi-probe trace -proxy-events /tmp/nhi-demo.fifo -adk-source captures/adk_coder_agent.py     # press Ctrl-C after ~2s"
    ./nhi-probe trace -proxy-events /tmp/nhi-demo.fifo -adk-source captures/adk_coder_agent.py
    pkill -x nhi-replay
end

function demo_determinism
    cd $NHI_REPO
    _build
    for w in 1 2 4 8 16
        _show "./nhi-probe trace -workers $w … -json | sha256sum"
        ./nhi-probe trace -workers $w -codex-session captures/codex_session.jsonl -adk-trace $TR \
            -proxy-events $PX -codex-config captures/codex_config.toml -adk-source $AS -json 2>/dev/null | sha256sum
    end
end

function demo_reset
    truncate -s 0 $NHI_RAW/demo_adk.jsonl $NHI_RAW/demo_codex.jsonl
    pkill -x nhi-replay
    rm -f /tmp/nhi-demo.fifo
    echo "demo files emptied, replay stopped"
end

function demo_tokens
    for f in demo_adk demo_codex
        set -l found (grep -o '"nhi":"[0-9a-f]*"' $NHI_RAW/$f.jsonl 2>/dev/null | sort -u)
        if set -q found[1]
            printf '%-11s %s\n' $f (string join ' ' $found)
        else
            printf '%-11s %s\n' $f "(no events yet)"
        end
    end
    echo "want: demo_adk a67b34875d4a, demo_codex 979b495122b7"
end
