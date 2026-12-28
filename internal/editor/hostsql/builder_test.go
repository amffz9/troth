package hostsql

import (
	"reflect"
	"testing"
)

var testBuilders = []Builder{
	{Method: "table", SQLArgument: 0, Kind: BuilderTable},
	{Method: "from", SQLArgument: 0, Kind: BuilderTable},
	{Method: "join", SQLArgument: 0, Kind: BuilderTable},
	{Method: "select", SQLArgument: 0, Kind: BuilderColumns},
	{Method: "where", SQLArgument: 0, Kind: BuilderCondition},
	{Method: "whereRaw", SQLArgument: 1, Kind: BuilderRaw},
}

func TestBuilderAt(t *testing.T) {
	orders := Table{Name: []string{"Billing", "dbo", "Orders"}, Alias: "o"}
	tests := []struct {
		name   string
		src    string
		ok     bool
		kind   BuilderKind
		tables []Table
		whole  bool
	}{
		{"condition", `<?php $qb->table('Billing.dbo.Orders o')->where('o.<|>Id = ?');`, true, BuilderCondition, []Table{orders}, true},
		{"table after the cursor", `<?php $qb->where('o.<|>Id = ?')->table('Billing.dbo.Orders o');`, true, BuilderCondition, []Table{orders}, true},
		{"static root", `<?php DB::table('Orders AS o')->select('<|>*');`, true, BuilderColumns, []Table{{Name: []string{"Orders"}, Alias: "o"}}, true},
		{"several tables", "<?php $qb\n  ->from('[dbo].[Orders]')\n  ->join('dbo.Customers c')\n  ->where('<|>c.Id = 1');", true, BuilderCondition,
			[]Table{{Name: []string{"dbo", "Orders"}}, {Name: []string{"dbo", "Customers"}, Alias: "c"}}, true},
		{"cursor in a table argument", `<?php $qb->from('A a')->join('<|>B b');`, true, BuilderTable, []Table{{Name: []string{"A"}, Alias: "a"}}, true},
		{"second argument", `<?php $qb->table('A')->whereRaw($x, 'a <|>= 1');`, true, BuilderRaw, []Table{{Name: []string{"A"}}}, true},
		{"method case", `<?php $qb->TABLE('A')->WHERE('<|>x');`, true, BuilderCondition, []Table{{Name: []string{"A"}}}, true},
		{"concat in the argument", `<?php $qb->table('A' . ' a')->where('x' . '<|>y');`, true, BuilderCondition, []Table{{Name: []string{"A"}, Alias: "a"}}, true},
		{"dynamic table", `<?php $qb->table($t)->where('<|>x = 1');`, true, BuilderCondition, nil, false},
		{"interpolated table", `<?php $qb->table("dbo.$t")->where('<|>x = 1');`, true, BuilderCondition, nil, false},
		{"not a plain table", `<?php $qb->table('(select 1) x')->where('<|>x = 1');`, true, BuilderCondition, nil, false},
		{"another chain", `<?php $a->table('A'); $qb->where('<|>x = 1');`, true, BuilderCondition, nil, true},
		{"nested chain not used", `<?php $qb->where('<|>x')->orWhere(function ($q) { $q->table('B'); });`, true, BuilderCondition, nil, true},
		{"query is not special", `<?php $db->query('SELECT <|>1');`, false, 0, nil, false},
		{"unconfigured method", `<?php $qb->having('<|>x');`, false, 0, nil, false},
		{"wrong argument", `<?php $qb->where('a', '<|>b');`, false, 0, nil, false},
		{"plain function", `<?php where('<|>x');`, false, 0, nil, false},
		{"in an array", `<?php $qb->where(['<|>x' => 1]);`, false, 0, nil, false},
		{"not an argument", `<?php $s = 'a<|>';`, false, 0, nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src, at := cursor(t, tc.src)
			ctx, ok := PHP.BuilderAt(src, at, testBuilders)
			if ok != tc.ok {
				t.Fatalf("ok = %v", ok)
			}
			if !ok {
				return
			}
			if ctx.Kind != tc.kind || ctx.Complete != tc.whole || !reflect.DeepEqual(ctx.Tables, tc.tables) {
				t.Errorf("got kind=%v complete=%v tables=%+v", ctx.Kind, ctx.Complete, ctx.Tables)
			}
			if !ctx.Fragment.Complete && tc.name == "condition" {
				t.Error("fragment not complete")
			}
		})
	}
	if _, ok := PHP.BuilderAt("x", 9, testBuilders); ok {
		t.Error("offset past the end")
	}
	if _, ok := PHP.BuilderAt(`<?php $db->query('SELECT 1');`, 20, nil); ok {
		t.Error("no builders configured")
	}
}
