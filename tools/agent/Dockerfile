FROM node:22-bookworm-slim

RUN apt-get update \
	&& apt-get install -y --no-install-recommends git ca-certificates \
	&& rm -rf /var/lib/apt/lists/*

RUN npm install -g @anthropic-ai/claude-code

ENV DISABLE_AUTOUPDATER=1 \
	CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1

USER node
WORKDIR /repo

# El prompt llega por stdin (docker run -i)
ENTRYPOINT ["claude", "-p", \
	"--model", "opus", \
	"--effort", "xhigh", \
	"--output-format", "json", \
	"--permission-mode", "acceptEdits", \
	"--allowedTools", "Read,Edit,Write,Glob,Grep", \
	"--add-dir", "/out"]
