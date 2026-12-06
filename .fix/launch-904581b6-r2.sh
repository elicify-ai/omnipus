O=/workspace/scratch/l4-redirect-end/.fix/out-904581b6-r2
HEAVY_RETRY75=20 /workspace/logs/bin/heavy-capped --timeout 6h --output $O bash /workspace/scratch/l4-redirect-end/.fix/fix-proof-904581b6-r2.sh > $O/heavy.out 2>&1 &
P=$!
echo "$(date -u '+%Y-%m-%dT%H:%M:%SZ') heavy-capped pid=$P" > $O/start.txt
wait $P
echo "exit=$?" > $O/heavy.exit
