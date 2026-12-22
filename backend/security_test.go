package main

import "testing"

func TestBuildSecurityAdvice(t *testing.T) {
	d := &sshAuditData{
		Hourly: []sshHourPoint{{Hour: "08", Count: 333}, {Hour: "09", Count: 3}},
		TopAttackIps: []sshAttackIP{
			{IP: "203.0.113.21", Count: 322},
			{IP: "203.0.113.22", Count: 77},
		},
		TopUsernames: []sshUsername{{User: "root", Count: 110}, {User: "admin", Count: 90}},
		SuccessIps:   []sshSuccessIP{{IP: "203.0.113.11", Count: 109, Trusted: true}, {IP: "1.2.3.4", Count: 1, Trusted: false}},
	}
	advice := buildSecurityAdvice(d)
	if len(advice) != 4 {
		t.Fatalf("期望 4 条建议，实际 %d", len(advice))
	}
	ids := map[string]bool{}
	for _, a := range advice {
		ids[a.ID] = true
	}
	for _, want := range []string{"A1", "A2", "A3", "A4"} {
		if !ids[want] {
			t.Errorf("缺少建议 %s", want)
		}
	}
}

func TestBuildSecurityAdviceClean(t *testing.T) {
	// 无攻击、成功登录都在白名单时不应产生误报
	d := &sshAuditData{
		Hourly:       []sshHourPoint{},
		TopAttackIps: []sshAttackIP{},
		TopUsernames: []sshUsername{},
		SuccessIps:   []sshSuccessIP{{IP: "203.0.113.11", Trusted: true}},
	}
	if got := buildSecurityAdvice(d); len(got) != 0 {
		t.Errorf("清洁数据不应有建议，实际 %d 条", len(got))
	}
}

func TestDefaultSecurityConfig(t *testing.T) {
	cfg := defaultSecurityConfig()
	if len(cfg.Hardening) < 3 || len(cfg.Playbook) < 3 {
		t.Fatal("兜底预案配置条目不足")
	}
	if cfg.IPGeo["203.0.113.21"] == "" {
		t.Error("兜底配置缺少攻击 IP 归属地")
	}
	if len(cfg.Investigation) < 4 || len(cfg.RootCause) < 3 {
		t.Fatal("兜底配置缺少排查过程/根因分析条目")
	}
}

func TestRenderSecurityEvidence(t *testing.T) {
	vars := map[string]string{
		"totalFailed": "655", "peakHour": "08", "peakCount": "333",
		"topIP": "203.0.113.21", "unknownCount": "0",
	}
	got := renderSecurityEvidence("失败 {totalFailed} 次，峰值 {peakHour}:00 {peakCount} 次，来源 {topIP}，未登记 {unknownCount}", vars)
	want := "失败 655 次，峰值 08:00 333 次，来源 203.0.113.21，未登记 0"
	if got != want {
		t.Fatalf("模板替换错误：got=%q want=%q", got, want)
	}
	// 未知占位符应原样保留，便于发现配置拼写错误
	if g := renderSecurityEvidence("{notExist} 保留", vars); g != "{notExist} 保留" {
		t.Errorf("未知占位符不应被吞掉：%q", g)
	}
}

func TestSecurityEvidenceVars(t *testing.T) {
	d := &sshAuditData{
		LogLines: 3802, TotalFailed: 655, TotalSuccess: 118,
		Hourly:       []sshHourPoint{{Hour: "08", Count: 333}},
		TopAttackIps: []sshAttackIP{{IP: "203.0.113.21", Count: 322}},
		TopUsernames: []sshUsername{{User: "root", Count: 110}},
		SuccessIps:   []sshSuccessIP{{IP: "203.0.113.11", Count: 109, Trusted: true}},
		Evidence: sshEvidence{Success: []sshEvidenceSample{
			{Type: "Accepted password"}, {Type: "Accepted password"},
		}},
	}
	v := securityEvidenceVars(d)
	checks := map[string]string{
		"logLines": "3802", "totalFailed": "655", "totalSuccess": "118",
		"peakHour": "08", "peakCount": "333", "topIP": "203.0.113.21",
		"topIPCount": "322", "rootTries": "110", "trustedCount": "1",
		"unknownCount": "0", "pubkeyCount": "0",
	}
	for k, want := range checks {
		if v[k] != want {
			t.Errorf("%s: got %q want %q", k, v[k], want)
		}
	}
}
