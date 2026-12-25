#!/usr/bin/env bash
# Writes the public lanes board's data to the file $1, and says in the job
# summary how much of GitHub's allowance the read used. The Lanes board
# workflow runs it, with GH_TOKEN and REPO set.
set -euo pipefail
out=$1

# GraphQL points and REST requests used so far this hour. The REST endpoint
# doesn't count GITHUB_TOKEN's GraphQL points, so this asks GraphQL, which
# charges nothing for the question. A failure here doesn't stop the update.
used() {
  echo "$(gh api graphql -f query='{rateLimit{used}}' --jq .data.rateLimit.used 2>/dev/null || echo '?')" \
    "$(gh api rate_limit --jq .resources.core.used 2>/dev/null || echo '?')"
}

read -r graphql core <<< "$(used)"
python3 "$(dirname "$0")/lanes.py" --repo "$REPO" board --public "$out" > /dev/null
read -r graphql2 core2 <<< "$(used)"
if [[ "$graphql$core$graphql2$core2" =~ ^[0-9]+$ ]]; then
  # Other workflows share the allowance, and its count can lag, so this is
  # only a rough guide. GraphQL's rateLimit(dryRun:true){cost} gives a
  # query's own cost.
  echo "While the board was read, the repo's allowance went down by $((graphql2 - graphql)) GraphQL points and $((core2 - core)) REST requests." \
    | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
fi
