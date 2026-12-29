package road

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestLionRoadParity(t *testing.T) {
	data, err := os.ReadFile("testdata/lion_road.json")
	if err != nil {
		t.Fatal(err)
	}
	var tapes []struct {
		Quick              bool
		Commands, Expected [][]any
	}
	if err = json.Unmarshal(data, &tapes); err != nil || len(tapes) != 2 {
		t.Fatal(err)
	}
	for _, tape := range tapes {
		s := New(Config{Quick: tape.Quick})
		if len(tape.Commands) == 0 || len(tape.Commands) != len(tape.Expected) {
			t.Fatal("empty or mismatched tape")
		}
		for i, cmd := range tape.Commands {
			in := Input{DY: int(cmd[1].(float64)), Held: cmd[2].(bool)}
			for j := 0; j < int(cmd[0].(float64)); j++ {
				Step(&s, []Input{in})
				in.DY = 0
			}
			p := s.Players[0]
			actual := []any{s.Tick, s.Phase, s.Left, p.At.Y, s.Target, p.HP, s.Cart, s.Bull, s.Breaks, p.Charge, p.Recovery}
			got, _ := json.Marshal(actual)
			want, _ := json.Marshal(tape.Expected[i])
			if !reflect.DeepEqual(got, want) {
				t.Errorf("quick %v step %d got %s want %s", tape.Quick, i, got, want)
			}
		}
	}
}
