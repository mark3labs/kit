package cmd

import (
	"testing"

	"github.com/spf13/viper"
)

// `kit remote` does not load the configuration: a config file that is
// damaged must not stop a connection to a different computer. Its client
// writes to the terminal of the user all the same, so the variable that turns
// the program status reports off must work without the configuration.
func TestProgramStatusVariableWorksWithoutTheConfiguration(t *testing.T) {
	// No InitConfig here, as for `kit remote`: only what init() set.
	if viper.ConfigFileUsed() != "" {
		t.Skip("a different test loaded a configuration")
	}
	// The variable can be set where the tests run. An empty value is the
	// same as no value, and t.Setenv puts the first value back afterwards.
	t.Setenv(programStatusEnv, "")
	if programStatusOff() {
		t.Fatalf("the reports are off by default")
	}
	for value, off := range map[string]bool{"false": true, "0": true, "true": false, "1": false} {
		t.Setenv(programStatusEnv, value)
		if got := programStatusOff(); got != off {
			t.Errorf("%s=%s: off = %v, want %v", programStatusEnv, value, got, off)
		}
	}
}

func TestRemoteSubcommandSelected(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"plain", []string{"remote", "--host", "homelab"}, true},
		{"global flag with value before remote", []string{"--config", "/tmp/broken.yml", "remote", "--list"}, true},
		{"attached value", []string{"--config=/tmp/x", "remote", "--pair", "ABCD2345"}, true},
		{"bool flag before remote", []string{"--debug", "remote", "--list"}, true},
		{"no remote", []string{"--config", "/tmp/x"}, false},
		{"other subcommand", []string{"daemon", "pair"}, false},
		{"empty", nil, false},
		{"short bool alias before remote", []string{"-c", "remote", "--list"}, true},
		{"short resume alias", []string{"-r", "remote", "--pair", "ABCD2345"}, true},
		{"short value flag consumes remote", []string{"-m", "remote"}, false},
		{"remote as flag value", []string{"--model", "remote"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := remoteSubcommandSelected(tc.args); got != tc.want {
				t.Fatalf("remoteSubcommandSelected(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}
