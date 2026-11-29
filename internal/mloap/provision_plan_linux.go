//go:build linux

package mloap

import (
	"fmt"
	"os"
	"path/filepath"
)

// VIFProvisionPlan is a read-only inventory. It does not confer ownership.
// Existing MLD parents or link VIFs are blockers to a *provisioning* transaction
// without a same-boot creation receipt. A separate retained BSS-only lease
// never creates or deletes them. The QSDK AP MLD-parent creation path is not proven by the current
// code. AP MLD netdev deletion has rebooted the reference T2, so no
// reversible VIF transaction can be armed from this evidence.
type VIFProvisionPlan struct {
	Existing []string
	Missing  []string
	Blockers []string
}

func (p VIFProvisionPlan) Ready() bool { return len(p.Blockers) == 0 }

func (o *LinuxOps) PlanVIFProvision(p Profile, mldInterface string) (VIFProvisionPlan, error) {
	var plan VIFProvisionPlan
	if o == nil || p.Validate() != nil || !validToken(mldInterface, 15) {
		return plan, ErrLinuxOwnership
	}
	o.defaults()
	var commonMLDPhy string
	for _, l := range p.Links {
		if l.Interface == mldInterface {
			return plan, ErrLinuxOwnership
		}
		group := readValue(filepath.Join(o.SysRoot, l.Radio, "mldphy_name"))
		phy := linkBase(filepath.Join(o.SysRoot, l.Radio, "phy80211"))
		if !validToken(group, 32) || !validToken(phy, 15) ||
			(commonMLDPhy != "" && group != commonMLDPhy) {
			plan.Blockers = append(plan.Blockers, fmt.Sprintf("%s: MLD phy membership unproved", l.Radio))
			continue
		}
		commonMLDPhy = group
		out, err := o.command("iw", "phy", phy, "info")
		if err != nil || !bandHasEHTAP(out, linkFrequency(l)) {
			plan.Blockers = append(plan.Blockers, fmt.Sprintf("%s: EHT AP capability unproved at %d MHz", l.Radio, linkFrequency(l)))
		}
	}
	for _, name := range append([]string{mldInterface}, linkNames(p.Links)...) {
		_, err := os.Lstat(filepath.Join(o.SysRoot, name))
		switch {
		case err == nil:
			plan.Existing = append(plan.Existing, name)
			plan.Blockers = append(plan.Blockers, name+": retained interface has no creation receipt")
		case os.IsNotExist(err):
			plan.Missing = append(plan.Missing, name)
		default:
			plan.Blockers = append(plan.Blockers, name+": existence cannot be determined")
		}
	}
	if len(plan.Existing) == 0 {
		plan.Blockers = append(plan.Blockers, "AP MLD parent creator has no qualified QSDK command or receipt hook")
	}
	plan.Blockers = append(plan.Blockers, "safe AP MLD link VIF deletion and rollback are unqualified on QSDK T2")
	if o.Fallback == nil || o.VerifyFallback() != nil {
		plan.Blockers = append(plan.Blockers, "independent fallback forwarding unproved")
	}
	return plan, nil
}

func linkNames(links []Link) []string {
	names := make([]string, len(links))
	for i, l := range links {
		names[i] = l.Interface
	}
	return names
}
