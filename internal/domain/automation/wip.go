package automation

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kanbanos/platform/internal/shared/id"
)

// Reporter is the identity_id of an assign_user or send_notification action that
// stands for the card's reporter.
const Reporter = "reporter"

// WIPTriggerConfig narrows a wip_limit_exceeded rule to a board, or to one
// column of it. Without a board every column with a limit counts.
type WIPTriggerConfig struct {
	BoardID   string `json:"board_id,omitempty"`
	ColumnKey string `json:"column_key,omitempty"`
}

// WIPColumn identifies a board column.
type WIPColumn struct {
	BoardID   string
	ColumnKey string
}

// WIPConfig reads and checks the trigger config of a wip_limit_exceeded rule.
func (t TriggerSpec) WIPConfig() (WIPTriggerConfig, error) {
	config := WIPTriggerConfig{}
	if len(t.Config) > 0 {
		if err := json.Unmarshal(t.Config, &config); err != nil {
			return config, err
		}
	}
	if config.BoardID != "" && !id.IsUUID(config.BoardID) {
		return config, fmt.Errorf("board_id %q is not a board ID", config.BoardID)
	}
	if config.ColumnKey != "" && config.BoardID == "" {
		return config, errors.New("column_key needs a board_id, because columns belong to a board")
	}
	return config, nil
}

// Owner is who answers for the rule: whoever last saved it, or its creator if
// that was not recorded.
func (d *Definition) Owner() string {
	if d.UpdatedBy != "" {
		return d.UpdatedBy
	}
	return d.CreatedBy
}
