package main

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Policy change check: JSON allowlist (1.5.0)", func() {
	yes := func(string) bool { return true }
	no := func(string) bool { return false }

	It("sees JSON without and with an allowlist as different methods", func() {
		Expect(ruleKey(ColumnRule{Method: "json"})).To(Equal("json"))
		Expect(ruleKey(ColumnRule{Method: "json", Options: map[string]any{"allow": []any{}}})).To(Equal("json+allow"))
		Expect(ruleKey(ColumnRule{Method: "lorem"})).To(Equal("lorem"))
	})

	It("lists a JSON rule without an allowlist when the policy moves to the allowlist", func() {
		old := map[string]string{"t.details": "json_pii:json"}
		cur := map[string]string{"t.details": "json_pii:json+allow"}
		rules := map[string]ColumnRule{"t.details": {Method: "json"}}
		ch := policyDiff("fp", old, cur, rules, yes, no)
		Expect(ch).To(HaveLen(1))
		Expect(ch[0].updatable()).To(BeTrue())
		Expect(ch[0].text()).To(Equal("t.details: suggestion json (all strings) → json (allowlist) (json_pii), rule is json (all strings)"))
	})

	It("does not list it again once the rule has the allowlist", func() {
		old := map[string]string{"t.details": "json_pii:json"}
		cur := map[string]string{"t.details": "json_pii:json+allow"}
		rules := map[string]ColumnRule{"t.details": {Method: "json", Options: map[string]any{"allow": []any{"contact.country"}}}}
		Expect(policyDiff("fp", old, cur, rules, yes, no)).To(BeEmpty())
	})
})
