package viewdisplay

import "testing"

func TestParse(t *testing.T) {
	for _, in := range []string{"", "null", "{}", `{"order":"default","rowProps":null}`} {
		o, err := Parse([]byte(in))
		if err != nil || !o.IsDefault() {
			t.Fatalf("%q: %+v %v", in, o, err)
		}
		if b, _ := o.Marshal(); string(b) != "{}" {
			t.Fatalf("%q marshals to %s", in, b)
		}
	}
	o, err := Parse([]byte(`{"order":"title","group":"cycle","completedDays":90,"rowProps":["id","id","labels"],"cardProps":[]}`))
	if err != nil || o.IsDefault() || len(o.RowProps) != 2 || o.CardProps == nil {
		t.Fatalf("%+v %v", o, err)
	}
	// LAUN-389: delegate is a row and card property.
	if o, err := Parse([]byte(`{"rowProps":["assignee","delegate"],"cardProps":["delegate"]}`)); err != nil || len(o.RowProps) != 2 || len(o.CardProps) != 1 {
		t.Fatalf("delegate prop: %+v %v", o, err)
	}
	// LAUN-401: swimlanes and the cycle property.
	if o, err := Parse([]byte(`{"lanes":"assignee","cardProps":["cycle"],"rowProps":["cycle"]}`)); err != nil || o.Lanes != "assignee" || o.IsDefault() {
		t.Fatalf("lanes: %+v %v", o, err)
	}
	if o, err := Parse([]byte(`{"lanes":"none"}`)); err != nil || !o.IsDefault() {
		t.Fatalf("lanes none is the default: %+v %v", o, err)
	}
	for _, bad := range []string{
		`[]`, `"x"`, `{"order":"nope"}`, `{"group":"state"}`, `{"completedDays":1}`, `{"rowProps":["x"]}`,
		`{"extra":1}`, `{"lanes":"state"}`, `{"lanes":1}`, `{"order":1}`, `{} {}`, `{"order":"title"} x`, `{"order":"\u0000"}`,
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Fatalf("%s was accepted", bad)
		}
	}
}
