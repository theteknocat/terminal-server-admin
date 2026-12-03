package ui

import (
	"errors"
	"strings"
	"testing"
)

func TestSaveWaitsForCertificates(t *testing.T) {
	a := loadedApp(t)
	list := a.certs
	open := func() {
		a.certs, a.certsErr, a.certsReady, a.modal, a.pager = nil, nil, false, nil, nil
		openFormFor(t, a, "peter-epp.dev")
		a.form.pUpload.SetValue("99") // a change that needs no certificate
	}

	open()
	saveForm(t, a)
	if !a.form.waiting || a.modal != nil || a.pager != nil {
		t.Fatalf("save must wait: modal=%+v msg=%q", a.modal, a.form.msg)
	}
	a.Update(certsMsg{list: list})
	if a.form.waiting || (a.pager == nil && a.modal == nil) {
		t.Fatalf("save must carry on once loaded: %q", a.form.msg)
	}
	if p, _ := a.formPlan(); p.NeedCert {
		t.Fatal("the existing certificate covers the names")
	}

	a.certs, a.certsReady, a.modal, a.pager = nil, false, nil, nil
	openFormFor(t, a, "peter-epp.dev") // unchanged: only the missing list makes it look like there is work
	saveForm(t, a)
	a.Update(certsMsg{list: list})
	if a.modal != nil || a.pager != nil || a.form.msg != "Nothing to save" {
		t.Fatalf("nothing changed: modal=%+v msg=%q", a.modal, a.form.msg)
	}

	open() // a failed load: says so before running certbot
	saveForm(t, a)
	a.Update(certsMsg{err: errors.New("boom")})
	if a.modal == nil || !strings.Contains(strings.Join(a.modal.body, " "), "certificate list") {
		t.Fatalf("expected a warning: modal=%+v msg=%q", a.modal, a.form.msg)
	}
	a.modal = nil
	if saveForm(t, a); !a.form.waiting || a.certsReady {
		t.Fatal("saving again retries the load")
	}
}
