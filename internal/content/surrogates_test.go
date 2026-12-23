package content

import "testing"

func TestAlertmanagerJSONSurrogates(t *testing.T) {
	config := []byte(`{"route":{"receiver":"a"},"receivers":[{"name":"a","slack_configs":[{"channel":"#x","title":"down \ud83d\udea8"}]}]}`)
	if _, _, err := ReadAlertmanager(config, nil); err != nil {
		t.Error(err)
	}
	if _, err := ReadAlertmanagerRouting(config); err != nil {
		t.Error(err)
	}
}
