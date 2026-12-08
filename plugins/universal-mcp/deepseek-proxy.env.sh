#!/usr/bin/env bash
# ChronoDAG Transparent Proxy Environment for DeepSeek (deepseek-chat / deepseek-reasoner)
# Start local proxy:
#   chronodag serve -mode record -listen 127.0.0.1:8787 -upstream https://api.deepseek.com -out deepseek-session.atrace
# Or wrap any agent directly:
#   chronodag wrap -host deepseek -out deepseek-session.atrace -- python your_agent.py

export CHRONODAG_PROXY_URL="${CHRONODAG_PROXY_URL:-http://127.0.0.1:8787}"
export DEEPSEEK_BASE_URL="${CHRONODAG_PROXY_URL}/v1"
export OPENAI_BASE_URL="${CHRONODAG_PROXY_URL}/v1"
export OPENAI_API_BASE="${CHRONODAG_PROXY_URL}/v1"
export CHRONODAG_PROVIDER="deepseek"
