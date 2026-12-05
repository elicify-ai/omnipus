env CGO_ENABLED=0 go test -p 1 -count=1 -tags goolm\,stdjson -run \^TestLockedSystemAgents_SkillOverridesReadOnlyAndNoSkillToolPolicy\$ -json ./pkg/gateway/ 
