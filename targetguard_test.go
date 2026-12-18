package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// recTx records the statements of a Build; fail makes the statements that
// start with a prefix fail.
type recTx struct {
	sql  []string
	fail map[string]error
}

func (t *recTx) Exec(_ context.Context, sql string) error {
	t.sql = append(t.sql, sql)
	for p, err := range t.fail {
		if strings.HasPrefix(sql, p) {
			return err
		}
	}
	return nil
}

func (t *recTx) index(prefix string) int {
	for i, s := range t.sql {
		if strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}

var _ = Describe("Safety of the target (SEC-002, SEC-003, BUG-001, BUG-002)", func() {
	cluster := func(sys string, oid int64, db string) ServerInfo {
		return ServerInfo{SystemID: sys, DatabaseOID: oid, Database: db, VersionNum: 180001, Version: "18.1"}
	}

	Describe("identity of a database", func() {
		It("is the same cluster and database, whatever the server's start time (a restart)", func() {
			same, known := sameDatabase(cluster("771", 16384, "nibble"), cluster("771", 16384, "nibble"))
			Expect(known).To(BeTrue())
			Expect(same).To(BeTrue())
			same, _ = sameDatabase(cluster("771", 16384, "nibble"), cluster("771", 16999, "nibble_test"))
			Expect(same).To(BeFalse())
			same, _ = sameDatabase(cluster("771", 16384, "nibble"), cluster("999", 16384, "nibble"))
			Expect(same).To(BeFalse())
		})
		It("counts as possibly the same database when a cluster cannot be identified (fail safe)", func() {
			same, known := sameDatabase(cluster("", 16384, "nibble"), cluster("771", 16384, "nibble"))
			Expect(known).To(BeFalse())
			Expect(same).To(BeFalse())
			Expect(cluster("", 16384, "nibble").Identity()).To(ContainSubstring("cluster not identifiable"))
		})
		It("notices that the Build connection reaches another database than was checked", func() {
			Expect(sameIdentity(cluster("771", 16384, "nibble"), cluster("771", 16384, "nibble"))).To(Succeed())
			Expect(sameIdentity(cluster("771", 16384, "nibble"), cluster("888", 20001, "nibble"))).To(MatchError(ContainSubstring("was checked")))
			Expect(sameIdentity(cluster("771", 16384, "nibble"), cluster("", 16384, "nibble"))).NotTo(Succeed())
			Expect(sameIdentity(cluster("", 1, "nibble"), cluster("", 1, "nibble"))).To(Succeed())
			Expect(sameIdentity(cluster("", 1, "nibble"), cluster("", 1, "other"))).NotTo(Succeed())
		})
		It("knows a database labelled production", func() {
			Expect(ServerInfo{Environment: "production"}.Production()).To(BeTrue())
			Expect(ServerInfo{Environment: "PROD"}.Production()).To(BeTrue())
			Expect(ServerInfo{Environment: "test"}.Production()).To(BeFalse())
			Expect(ServerInfo{}.Production()).To(BeFalse())
			Expect(cluster("771", 5, "x").IdentityText()).To(Equal("cluster 771, database x (oid 5)"))
			i := cluster("771", 5, "x")
			i.Environment = "test"
			Expect(i.IdentityText()).To(HaveSuffix(", environment test"))
		})
	})

	Describe("the role check (BUG-001)", func() {
		It("uses MEMBER on PostgreSQL 15 and SET from 16 on", func() {
			Expect(roleSetSQL(150010)).To(ContainSubstring("'MEMBER'"))
			Expect(roleSetSQL(150010)).NotTo(ContainSubstring("'SET'"))
			Expect(roleSetSQL(160000)).To(ContainSubstring("'SET'"))
			Expect(roleSetSQL(180001)).To(ContainSubstring("'SET'"))
		})
	})

	Describe("locks per target schema (BUG-002)", func() {
		It("takes one lock per schema, in sorted order, with pgTestBuilder's own key", func() {
			sql := buildLockSQL([]string{"ni_b", "ni_a"})
			a, b := strings.Index(sql, "hashtext('ni_a')"), strings.Index(sql, "hashtext('ni_b')")
			Expect(a).To(BeNumerically(">", 0))
			Expect(b).To(BeNumerically(">", a))
			Expect(strings.Count(sql, "pg_try_advisory_xact_lock(1347699233, ")).To(Equal(2))
			Expect(sql).To(ContainSubstring("another Build into schema % is running', 'ni_b'"))
		})
		It("overlapping sets share the lock of the schema they have in common", func() {
			ab, bc := buildLockSQL([]string{"a", "b"}), buildLockSQL([]string{"b", "c"})
			Expect(ab).To(ContainSubstring("hashtext('b')"))
			Expect(bc).To(ContainSubstring("hashtext('b')"))
		})
	})

	Describe("the Build transaction", func() {
		plan := func() *StructurePlan {
			return &StructurePlan{Pairs: []SchemaPair{{"nibble", "ni_nibble"}}, Counts: map[string]int{}}
		}
		It("locks, checks the target again, and only then drops, with a waiting limit", func() {
			tx := &recTx{}
			checked := -1
			_, err := ExecutePlan(context.Background(), tx, plan(), nil, func(context.Context) error {
				checked = len(tx.sql)
				return nil
			}, nil)
			Expect(err).NotTo(HaveOccurred())
			lock, drop := tx.index("DO $$BEGIN"), tx.index("DROP SCHEMA")
			Expect(lock).To(BeNumerically(">=", 0))
			Expect(checked).To(Equal(lock + 1))
			Expect(drop).To(BeNumerically(">", checked))
			Expect(tx.sql[drop-1]).To(Equal("SET LOCAL lock_timeout = '30s'"))
			Expect(tx.sql[drop+2]).To(Equal("SET LOCAL lock_timeout = 0"))
		})
		It("drops nothing when the check fails", func() {
			tx := &recTx{}
			_, err := ExecutePlan(context.Background(), tx, plan(), nil, func(context.Context) error {
				return errors.New("target: the connection now reaches another database")
			}, nil)
			Expect(err).To(MatchError(ContainSubstring("another database")))
			Expect(tx.index("DROP SCHEMA")).To(Equal(-1))
		})
		It("stops at once when another Build holds a schema", func() {
			tx := &recTx{fail: map[string]error{"DO $$BEGIN": &pgconn.PgError{Code: "55P03", Message: "another Build into schema ni_nibble is running"}}}
			_, err := ExecutePlan(context.Background(), tx, plan(), nil, nil, nil)
			Expect(err).To(MatchError("another Build into schema ni_nibble is running"))
			Expect(tx.index("DROP SCHEMA")).To(Equal(-1))
		})
		It("says so when another session keeps the target schema busy", func() {
			tx := &recTx{fail: map[string]error{"DROP SCHEMA": &pgconn.PgError{Code: "55P03", Message: "canceling statement due to lock timeout"}}}
			_, err := ExecutePlan(context.Background(), tx, plan(), nil, nil, nil)
			Expect(err).To(MatchError("another session is using schema ni_nibble (waited 30s): close it and try again"))
		})
	})

	Describe("objects in other schemas (SEC-002)", func() {
		It("finds the objects that were not in the confirmation", func() {
			Expect(newExternal([]string{"view rep.v"}, []string{"view rep.v", "table constraint fk_x on sales.x"})).
				To(Equal([]string{"table constraint fk_x on sales.x"}))
			Expect(newExternal(nil, nil)).To(BeEmpty())
		})
		It("explains the stop, with the list", func() {
			e := &ExternalError{Objects: []string{"view rep.v_orders"}}
			Expect(e.Error()).To(Equal("DROP SCHEMA ... CASCADE would also drop 1 object(s) in other schemas:\nview rep.v_orders"))
			Expect(e.Error()).NotTo(ContainSubstring("nothing was changed"))
			e.Confirmed = true
			Expect(e.Error()).To(HavePrefix("since the confirmation, 1 more"))
		})
		It("records who accepted the drop, and why, for the audit report", func() {
			var none *BuildGuard
			Expect(none.DropAudit()).To(Equal("none"))
			Expect((&BuildGuard{}).DropAudit()).To(Equal("none"))
			g := &BuildGuard{External: []string{"view rep.v2", "view rep.v1"}, DropReason: "old report views", DropBy: "robert"}
			Expect(g.DropAudit()).To(Equal("2 dropped, accepted by robert (old report views): view rep.v1; view rep.v2"))
		})
		It("names them in the Structure SQL script", func() {
			p := &StructurePlan{Pairs: []SchemaPair{{"nibble", "ni_nibble"}}, Counts: map[string]int{}, External: []string{"view rep.v_orders"}}
			script := p.Script("")
			Expect(script).To(ContainSubstring("-- WARNING: DROP SCHEMA ... CASCADE below also drops 1 object(s) in other schemas"))
			Expect(strings.Index(script, "--   view rep.v_orders")).To(BeNumerically("<", strings.Index(script, "DROP SCHEMA IF EXISTS")))
		})
		It("gives two runs in the same second their own files, also when they start together", func() {
			dir := GinkgoT().TempDir()
			base := filepath.Join(dir, "ni_nibsec_20261218_100809_run")
			f1, b1, err := createUnique(base, ".log", 0o644, "_detailed.log")
			Expect(err).NotTo(HaveOccurred())
			defer f1.Close()
			Expect(b1).To(Equal(base))
			f2, b2, err := createUnique(base, ".log", 0o644, "_detailed.log")
			Expect(err).NotTo(HaveOccurred())
			defer f2.Close()
			Expect(b2).To(Equal(base + "_2"))
			Expect(os.WriteFile(base+"_3_detailed.log", nil, 0o644)).To(Succeed())
			f3, b3, err := createUnique(base, ".log", 0o644, "_detailed.log")
			Expect(err).NotTo(HaveOccurred())
			defer f3.Close()
			Expect(b3).To(Equal(base + "_4"))
		})
		It("never gives the same name twice when many runs start at once", func() {
			dir := GinkgoT().TempDir()
			base := filepath.Join(dir, "x_run")
			names := make(chan string, 20)
			done := make(chan bool)
			for i := 0; i < 20; i++ {
				go func() {
					f, b, err := createUnique(base, ".log", 0o644)
					if err == nil {
						f.Close()
					}
					names <- b
					done <- true
				}()
			}
			for i := 0; i < 20; i++ {
				<-done
			}
			close(names)
			seen := map[string]bool{}
			for n := range names {
				Expect(seen[n]).To(BeFalse(), n)
				seen[n] = true
			}
			Expect(seen).To(HaveLen(20))
		})
		It("starts a message in a dialog with a capital", func() {
			Expect(capFirst("since the confirmation")).To(Equal("Since the confirmation"))
			Expect(capFirst("")).To(Equal(""))
		})
		It("checks nothing without a guard (a Calculate)", func() {
			var g *BuildGuard
			Expect(g.checkSource(context.Background(), nil)).To(Succeed())
			Expect(g.checkTarget(context.Background(), nil, nil)).To(Succeed())
		})
	})

	Describe("registered test targets (targets.json)", func() {
		tgt := ConnSettings{Host: "DB1.example.org", Port: "", Database: "nibble_test", Schema: "ni_core, ni_hr"}

		It("allows every target when there is no file", func() {
			reg, err := loadTargetRegistry(GinkgoT().TempDir())
			Expect(err).NotTo(HaveOccurred())
			Expect(reg).To(BeNil())
			Expect(reg.Refused(tgt)).To(BeEmpty())
		})
		It("allows only matching targets, per schema", func() {
			dir := GinkgoT().TempDir()
			Expect(os.WriteFile(filepath.Join(dir, "targets.json"), []byte(`{"allowed": ["db1.example.org:5432/nibble_test/ni_c*"]}`), 0o644)).To(Succeed())
			reg, err := loadTargetRegistry(dir)
			Expect(err).NotTo(HaveOccurred())
			Expect(reg.Refused(tgt)).To(Equal([]string{"db1.example.org:5432/nibble_test/ni_hr"}))
			other := tgt
			other.Schema = "ni_core"
			Expect(reg.Refused(other)).To(BeEmpty())
			other.Database = "nibble"
			Expect(reg.Refused(other)).To(HaveLen(1))
		})
		It("allows nothing when the file cannot be read", func() {
			dir := GinkgoT().TempDir()
			Expect(os.WriteFile(filepath.Join(dir, "targets.json"), []byte(`{"allowed": [`), 0o644)).To(Succeed())
			_, err := loadTargetRegistry(dir)
			Expect(err).To(MatchError(ContainSubstring("targets.json")))
			Expect(os.WriteFile(filepath.Join(dir, "targets.json"), []byte(`{"allowed": ["db1:5432/x/["]}`), 0o644)).To(Succeed())
			_, err = loadTargetRegistry(dir)
			Expect(err).To(MatchError(ContainSubstring("pattern")))
		})
	})
})
