package programs

// FR-009/S-41 + founder Q1 A: use real config constructors and the real
// allowedOrigin, not bus's synthetic s1AllowFromSettings(true, ...) predicate.
import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestS1ProgramsWebChat_FreshEligibility(t *testing.T) {
	for _, source := range []string{"DefaultConfig", "missing_config_file"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			cfg := config.DefaultConfig()
			if source == "missing_config_file" {
				var err error
				cfg, err = config.LoadConfig(filepath.Join(home, "config.json"))
				require.NoError(t, err)
			}
			for _, row := range []struct {
				name    string
				origins []bus.Origin
			}{
				{"web", []bus.Origin{bus.OriginWeb}},
				{"independent", []bus.Origin{bus.OriginIndependent}},
				{"web_and_independent", []bus.Origin{bus.OriginWeb, bus.OriginIndependent}},
			} {
				t.Run(row.name, func(t *testing.T) {
					allow := allowedOrigin(cfg)
					for _, origin := range row.origins {
						assert.True(t, allow(origin), "S-41/Q1 A: the real fresh-config origin setting is ON for %q", origin)
					}
					provenance := bus.NewProvenance(row.origins...)
					assert.True(t, provenance.Eligible(allow), "S-41: never-changed web/independent origins must be eligible")
					assert.Empty(t, provenance.WithheldOrigins(allow), "S-41: no withheld-origin notice for the default-on origins")
				})
			}
		})
	}
}

func TestS1ProgramsWebChat_EligibilityControls(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	cfg := config.DefaultConfig()
	connector := bus.ConnectorOrigin("telegram")
	require.False(t, allowedOrigin(cfg)(connector), "FR-009: an untouched connector remains default off")
	require.Equal(t, []bus.Origin{connector}, bus.NewProvenance(connector).WithheldOrigins(allowedOrigin(cfg)))
	cfg.Programs.WebChatAllowed = false // the person's explicit off, never a fresh-default oracle
	for _, origin := range []bus.Origin{bus.OriginWeb, bus.OriginIndependent} {
		require.False(t, allowedOrigin(cfg)(origin), "S-42/Q1 A: explicit off withholds %q", origin)
		provenance := bus.NewProvenance(origin)
		require.False(t, provenance.Eligible(allowedOrigin(cfg)))
		require.Equal(t, []bus.Origin{origin}, provenance.WithheldOrigins(allowedOrigin(cfg)))
	}
}
