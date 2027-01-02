#!/bin/sh
# Decides which checks a pull request needs from the files it changes, which
# come on stdin, one a line, with both names of a renamed file. changes.yml
# runs it. No files means that everything runs, as on a push to main.
#
# It lists what can be skipped, so a file that nobody listed runs everything.
# It prints, as true or false:
#
#   client   whether the Client workflow's jobs run
#   code     whether the Server, Web and Coverage workflows' jobs run
#   release  whether only the release's files changed, so that no jobs run
#            and main's own checks decide (wait-for-main.sh)
#   skills   whether the Skills workflow has anything to check
#
# Usage: what-changed.sh < files
set -eu

client=false
code=false
skills=false
release=true
any=false

while IFS= read -r file; do
	[ -n "$file" ] || continue
	any=true

	case $file in
	CHANGELOG.md | .release-please-manifest.json | release-please-config.json) ;;
	*) release=false ;;
	esac

	case $file in
	.claude/skills/* | .github/workflows/changes.yml | .github/workflows/skills.yml) skills=true ;;
	esac

	case $file in
	# A build or a test reads these: the Worker's pages, the page that
	# "flarefs login" ends on, and the client's archives. A client test
	# compares docs/cli/ with the commands.
	docs/brand/web/favicon.svg | \
		docs/brand/lockups/flarefs-horizontal.svg | \
		docs/brand/lockups/flarefs-horizontal-reversed-transparent.svg | \
		docs/using.md | \
		docs/cli/*) needs=all ;;
	# Docs and skills. client/README.md goes into the client's archives too,
	# but nothing it says can break them.
	README.md | GLOSSARY.md | AGENTS.md | client/README.md | server/README.md | web/README.md) needs=none ;;
	docs/* | .claude/skills/*) needs=none ;;
	renovate.json | spikes/*) needs=none ;;
	# The workflows that check the code, and then every other one.
	.github/workflows/client.yml | .github/workflows/changes.yml) needs=all ;;
	.github/workflows/server.yml | .github/workflows/web.yml | .github/workflows/codecov.yml) needs=code ;;
	.github/workflows/*) needs=none ;;
	# Nothing in client/ reads the web app.
	web/*) needs=code ;;
	*) needs=all ;;
	esac

	case $needs in
	all)
		[ "$client" = true ] || echo "The client's checks run for $file" >&2
		client=true
		code=true
		;;
	code)
		[ "$code" = true ] || echo "The other checks run for $file" >&2
		code=true
		;;
	esac
done

if [ "$any" = false ]; then
	client=true
	code=true
	skills=true
	release=false
elif [ "$release" = true ]; then
	echo "Only the release's files changed, so main's checks decide" >&2
	client=false
	code=false
fi

echo "client=$client"
echo "code=$code"
echo "release=$release"
echo "skills=$skills"
