# 85e5183d8a91ee87ef2fefdc56721ba9b3dea8e1
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
O=/workspace/scratch/2084-final/.gate/out4-85e; mkdir -p $O; cd /workspace/scratch/2084-final
export TMPDIR=/data/teams/b/root/tmp; mkdir -p $TMPDIR 2>/dev/null; [ -w "$TMPDIR" ] || export TMPDIR=/tmp; echo "TMPDIR=$TMPDIR"
mkdir -p pkg/gateway/spa/assets; [ -f pkg/gateway/spa/index.html ] || echo '<!doctype html>' > pkg/gateway/spa/index.html; touch pkg/gateway/spa/assets/.keep
echo "# 85e5183d8a91ee87ef2fefdc56721ba9b3dea8e1" > $O/summary.txt
CGO_ENABLED=0 go vet -tags goolm,stdjson,s1seams ./pkg/tools/ > $O/govet.log 2>&1; echo "govet=$?" >> $O/summary.txt
CGO_ENABLED=0 go test -tags goolm,stdjson,s1seams -count=1 -p 1 ./pkg/tools/ > $O/gotest.log 2>&1; echo "gotest=$?" >> $O/summary.txt
export npm_config_cache=/cache/npm
npm ci --ignore-scripts > $O/npmci.log 2>&1; echo "npmci=$?" >> $O/summary.txt
npm run typecheck > $O/typecheck.log 2>&1; echo "typecheck=$?" >> $O/summary.txt
npm run lint:design-system-locks > $O/dslocks.log 2>&1; echo "dslocks=$?" >> $O/summary.txt
npx eslint src/components/chat/tools/TaskToolUI.tsx src/components/calendar/FullCalendarView.tsx src/components/calendar/types.ts src/components/panel-shell/registry.tsx src/components/panel-shell/types.ts src/components/screens/CalendarScreen.tsx 'src/routes/_app/workspaces.$workspaceId.calendar.tsx' > $O/eslint.log 2>&1; echo "eslint=$?" >> $O/summary.txt
npx vitest run src/components/chat/tools src/components/calendar src/components/screens/CalendarScreen src/components/panel-shell src/routes/_app > $O/vitest.log 2>&1; echo "vitest=$?" >> $O/summary.txt
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
