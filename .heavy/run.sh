GOMAXPROCS=4 CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -count=1 -run '^TestPlanEngine_PlayPlan_DropsVerdictFromBeforeStopAfterReadmission$' ./pkg/agent
