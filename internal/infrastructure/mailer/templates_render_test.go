package mailer

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Données d'exemple de chaque template (docs/emails-styles.md). Un template
// ajouté dans templates/ doit avoir sa ligne ici : TestEveryTemplateHasAFixture
// le rappelle.
func templateFixtures() map[string]interface{} {
	base := EmailBaseData{BrandName: "Wello Resto", BrandLogoURL: BrandLogoURL, SupportEmail: SupportEmail, Year: 2026}
	brand := NewMerchantBrand("Trattoria Nonna Lucia", "https://example.com/logo.png", "#8C1C2B", "#ffffff")
	brand.Code = "nonna-lucia"
	booking := BookingMessageData{
		EmailBaseData: base, Brand: brand, MerchantName: brand.Name, CustomerName: "Camille",
		BookingNumber: "R-48213", DateLabel: "samedi 7 novembre 2026", TimeLabel: "20:00", PartySize: 4,
		ManagementLink: "https://rsv.welloresto.fr/restaurant/nonna-lucia/booking/R-48213",
		CalendarLink:   "https://calendar.google.com/calendar/render?action=TEMPLATE",
	}
	est := Establishment{ID: "212", Name: "Le Petit Zinc", Address: "4 place Saint-Louis, 57000 Metz"}
	dunning := map[string]interface{}{"MerchantName": est.Name, "Establishment": est, "SuspensionDeadline": "09/11/2026"}
	return map[string]interface{}{
		"booking_confirmation.html":   booking,
		"booking_reminder.html":       booking,
		"booking_modification.html":   booking,
		"booking_cancellation.html":   booking,
		"booking_reconfirmation.html": booking,
		"booking_post_visit.html":     BookingPostVisitData{EmailBaseData: base, Brand: brand, MerchantName: brand.Name, CustomerName: "Camille"},
		"waitlist_available.html":     WaitlistAvailableData{EmailBaseData: base, Brand: brand, MerchantName: brand.Name, CustomerName: "Camille", PartySize: 2, ExpiryMinutes: 15},
		"scannorder_payout.html": ScanNOrderConfirmationData{
			Brand: brand, MerchantName: brand.Name, OrderTotal: "33,00 €", OrderNumber: "142", OrderDate: "26/10/2026",
			TrackingURL: "https://scannorder.welloresto.fr/suivi/abc", PrivacyURL: "https://welloresto.fr/confidentialite",
		},
		"customer_refund.html": RefundData{
			Brand: brand, MerchantName: brand.Name, Amount: "15,50 €", PaymentMethod: "visa", PaymentDetail: "•••• 4242",
			ReceiptURL: "https://pay.stripe.com/receipts/abc",
		},
		"invoice_email.html": InvoiceEmailData{Brand: brand, MerchantName: brand.Name, CustomerName: "Camille", ReceiptNumber: "F-2026-0042", OrderNumber: "1042"},
		"booking_guarantee_charged.html": BookingGuaranteeChargedData{
			Brand: brand, MerchantName: brand.Name, CustomerName: "Camille", FeeLabel: "Frais de non-présentation",
			Amount: "40,00 €", DateLabel: "samedi 7 novembre 2026", TimeLabel: "20:00", Card: "Visa •••• 4242",
			PolicyText:    "En cas d'absence ou d'annulation moins de 24 h avant, des frais de 10,00 € par personne pourront être prélevés.",
			ReceiptNumber: "T-2026-0042",
		},
		"booking_guarantee_payment_link.html": BookingGuaranteePaymentLinkData{
			Brand: brand, MerchantName: brand.Name, CustomerName: "Camille", FeeLabel: "Frais de non-présentation",
			Amount: "40,00 €", DateLabel: "samedi 7 novembre 2026", TimeLabel: "20:00",
			PaymentURL: "https://checkout.stripe.com/c/pay/cs_test_abc", ExpiresLabel: "08/11/2026 à 20:00",
		},
		"booking_guarantee_auto_charge_notice.html": BookingGuaranteeAutoChargeNoticeData{
			Brand: brand, MerchantName: brand.Name, MerchantPhone: "03 87 00 00 00", CustomerName: "Camille",
			FeeLabel: "Frais de non-présentation", Amount: "40,00 €", DateLabel: "samedi 7 novembre 2026", TimeLabel: "20:00",
			ChargeDateLabel: "jeudi 12 novembre 2026", Card: "Visa •••• 4242",
			PolicyText: "En cas d'absence ou d'annulation moins de 24 h avant, des frais de 10,00 € par personne pourront être prélevés.",
		},
		"booking_guarantee_auto_charge_failed.html": BookingGuaranteeAutoChargeFailedData{
			Establishment: est, MerchantName: est.Name, CustomerName: "Camille Martin", CustomerPhone: "+33 6 12 34 56 78",
			CustomerEmail: "camille@example.com", BookingNumber: "R-48213", FeeLabel: "Frais de non-présentation", Amount: "40,00 €",
			DateLabel: "samedi 7 novembre 2026", TimeLabel: "20:00", Reason: "Fonds insuffisants sur la carte du client.",
			DeadlineLabel: "samedi 14 novembre 2026", BackOfficeURL: "https://my.welloresto.fr/reservations/list",
		},
		"review_request.html": ReviewRequestEmailData{
			Brand: brand, MerchantName: brand.Name, CustomerName: "Camille",
			ReviewURL:      "https://search.google.com/local/writereview?placeid=ChIJN1t_tDeuEmsRUsoyG83frY4",
			UnsubscribeURL: "https://scannorder.welloresto.fr/desinscription/avis/abc",
		},
		"loyalty_message.html": LoyaltyMessageEmailData{
			Brand: brand, MerchantName: brand.Name, CustomerName: "Camille", Subject: "Une récompense vous attend",
			Title: "Merci, Camille !", Sub: "Une récompense vous attend chez " + brand.Name,
			Rewards: []LoyaltyMessageReward{{Label: "Dessert offert", Until: "jusqu'au 28/01/2027"}},
			Body:    "Elle s'appliquera toute seule à votre prochaine commande.", UnsubscribeURL: "https://scannorder.welloresto.fr/stop/abc",
		},
		"customer_account_statement.html": CustomerAccountEmailData{
			Brand: brand, MerchantName: brand.Name, CustomerName: "Camille", BalanceLabel: "Ardoise 35,00 €",
			AmountDue: "35,00 €", PeriodLabel: "du 01/09/2026 au 17/11/2026", PaymentURL: "https://api.welloresto.fr/pay/account/abc",
		},
		"customer_account_reminder.html": CustomerAccountEmailData{
			Brand: brand, MerchantName: brand.Name, CustomerName: "Camille", BalanceLabel: "Ardoise 35,00 €",
			AmountDue: "35,00 €", SinceLabel: "12/10/2026", PaymentURL: "https://api.welloresto.fr/pay/account/abc",
		},
		"payout_notification.html": PayoutData{
			Establishment: est, MerchantName: est.Name, Amount: "1284.60 €", ArrivalDate: "23/10/2026", PayoutID: "po_1Q8xK2",
		},
		"payout_documents.html": PayoutDocumentsData{
			Establishment: est, MerchantName: est.Name, PayoutID: "po_1Q8xK2", Amount: "1 284,60 €", ArrivalDate: "23/10/2026",
			BackOfficeURL: "https://backoffice.welloresto.fr/payouts",
		},
		"commission_invoice.html": CommissionInvoiceData{
			Establishment: est, MerchantName: est.Name, InvoiceNumber: "WRC-2026-10-0007", Month: "octobre 2026",
			Amount: "42,00 €", PayoutCount: 4, BackOfficeURL: "https://backoffice.welloresto.fr/invoices",
		},
		"subscription_invoice.html": SubscriptionInvoiceData{
			Establishment: est, MerchantName: est.Name, InvoiceNumber: "WR-2026-10-0412", Amount: "89,00 €",
			Period: "du 01/10/2026 au 31/10/2026", HostedURL: "https://invoice.stripe.com/i/abc",
		},
		"attestation_email.html": map[string]string{
			"MerchantName": est.Name, "Software": "Wello Resto", "Version": "2.1.6", "SupportEmail": SupportEmail,
		},
		"dunning_first_notice.html":    map[string]interface{}{"MerchantName": est.Name, "Establishment": est},
		"dunning_second_notice.html":   dunning,
		"dunning_weekly_reminder.html": map[string]interface{}{"MerchantName": est.Name, "Establishment": est},
		"dunning_final_notice.html":    dunning,
		"trial_expiry_reminder.html": map[string]interface{}{
			"MerchantName": est.Name, "Establishment": est, "DaysRemaining": 7, "TrialEndsAt": "02/11/2026",
		},
		"demo_confirmation.html": DemoConfirmationData{
			EmailBaseData: base, Establishment: "Le Comptoir", DateLabel: "lundi 28 septembre 2026", TimeLabel: "9h00",
			Phone: "06 00 00 00 00", GoogleCalendarLink: "https://calendar.google.com/calendar/render?action=TEMPLATE",
		},
		"demo_request.html": demoRequestFixture("depliant · print · dpl_sno_brn_2610"),
		"ops_alert.html": OpsAlertData{Env: "prod", Groups: []OpsAlertGroup{
			{Kind: "stripe_async_failed", MerchantID: "212", MerchantName: est.Name, Occurrences: 3,
				FirstAt: "11/12/2026 19:02", LastAt: "11/12/2026 19:14", SubjectType: "payment_intent", SubjectID: "pi_3Q",
				Sample: `{"operation":"refund","error":"stripe: timeout"}`},
			{Kind: "panic_recovered", Occurrences: 1, FirstAt: "11/12/2026 19:05", LastAt: "11/12/2026 19:05",
				SubjectType: "goroutine", SubjectID: "orders.platform_ready"},
		}},
		"otp.html":            MFAMailData{EmailBaseData: base, MFACode: "482913", ExpiresIn: 10},
		"password_reset.html": PasswordResetMailData{EmailBaseData: base, FirstName: "Sarah", ResetURL: "https://backoffice.welloresto.fr/reset-password?token=abc", ExpiresIn: 30},
		"merchant_user_linked.html": map[string]interface{}{
			"BrandName": "Wello Resto", "Year": 2026, "FirstName": "Sarah", "MerchantName": est.Name,
		},
		"account_confirmation.html": ConfirmationEmailData{
			EmailBaseData: base, FirstName: "Sarah", ConfirmationURL: "https://backoffice.welloresto.fr/confirm?token=abc",
		},
		"planning_week_published.html": map[string]interface{}{
			"Brand": NewMerchantBrand(est.Name, "", "#1F5135", ""), "MerchantName": est.Name, "EmployeeName": "Yanis",
			"WeekLabel": "la semaine du 2 au 8 novembre", "PlanningURL": "https://backoffice.welloresto.fr/planning/weeks/42",
			"Shifts": []struct{ DayLabel, StartTime, EndTime, PositionLabel string }{
				{"Lundi 2", "11:00", "15:00", "Salle"}, {"Mercredi 4", "18:00", "23:00", ""},
			},
		},
	}
}

// Chaque template se rend sans erreur ni trou. MAILER_PREVIEW_DIR=<dossier>
// écrit les rendus dans ce dossier pour les ouvrir dans un navigateur.
func TestEveryTemplateRenders(t *testing.T) {
	previewDir := os.Getenv("MAILER_PREVIEW_DIR")
	for name, data := range templateFixtures() {
		t.Run(name, func(t *testing.T) {
			html, err := RenderTemplate(name, data)
			if err != nil {
				t.Fatalf("RenderTemplate() error = %v", err)
			}
			for _, bad := range []string{"<no value>", "%!", "<nil>"} {
				if strings.Contains(html, bad) {
					t.Errorf("le rendu contient %q : un champ ou un printf du template est faux", bad)
				}
			}
			if !strings.Contains(html, "<!DOCTYPE html>") || !strings.Contains(html, "</html>") {
				t.Error("document incomplet : doc_start / doc_end manquant")
			}
			if previewDir != "" {
				if err := os.WriteFile(filepath.Join(previewDir, name), []byte(html), 0o644); err != nil {
					t.Fatalf("écriture de l'aperçu : %v", err)
				}
			}
		})
	}
}

func TestEveryTemplateHasAFixture(t *testing.T) {
	fixtures := templateFixtures()
	entries, err := fs.ReadDir(templateFS, "templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "partial_") {
			continue
		}
		if _, ok := fixtures[e.Name()]; !ok {
			t.Errorf("%s n'a pas de données d'exemple dans templateFixtures", e.Name())
		}
	}
}

// Les relances d'abonnement sont restées des mois sans template : le rendu
// échouait au moment de l'envoi, journalisé puis ignoré. Tout nom de template
// cité dans le code Go doit exister dans templates/.
func TestTemplatesReferencedInCodeExist(t *testing.T) {
	ref := regexp.MustCompile(`"([a-z0-9_]+\.html)"`)
	root := filepath.Join("..", "..", "..")
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range ref.FindAllSubmatch(src, -1) {
				name := string(m[1])
				if _, err := fs.Stat(templateFS, "templates/"+name); err != nil {
					t.Errorf("%s cite le template %s, absent de templates/", path, name)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewMerchantBrand(t *testing.T) {
	cases := []struct {
		color, text, wantColor, wantText string
	}{
		{"#8C1C2B", "#ffffff", "#8C1C2B", "#ffffff"},
		{"", "", DefaultBrandColor, DefaultBrandTextColor},
		{"red", "", DefaultBrandColor, DefaultBrandTextColor},
		{"#F2C4CE", "", "#F2C4CE", "#1a1a1a"}, // rose clair : texte foncé
		{"#0036d9", "nope", "#0036d9", "#ffffff"},
	}
	for _, c := range cases {
		b := NewMerchantBrand("X", "javascript:alert(1)", c.color, c.text)
		if b.Color != c.wantColor || b.TextColor != c.wantText {
			t.Errorf("NewMerchantBrand(%q, %q) = %q / %q, want %q / %q", c.color, c.text, b.Color, b.TextColor, c.wantColor, c.wantText)
		}
		if b.LogoURL != "" {
			t.Errorf("logo non http(s) conservé : %q", b.LogoURL)
		}
	}
}

func TestInitials(t *testing.T) {
	cases := map[string]string{
		"Croq'O Pizzas":       "CP",
		"Timgad":              "T",
		"  le petit   zinc  ": "LP",
		"L'Atelier du Goût":   "LD",
		"123 Burger":          "1B",
		"":                    "",
		"« Chez Baba »":       "CB",
	}
	for name, want := range cases {
		if got := initials(name); got != want {
			t.Errorf("initials(%q) = %q, want %q", name, got, want)
		}
	}
	if b := NewMerchantBrand("Chez Baba", "", "", ""); b.Initials != "CB" {
		t.Errorf("NewMerchantBrand ne pose pas les initiales : %q", b.Initials)
	}
}

func TestFormatEuros(t *testing.T) {
	cases := map[int64]string{
		0:        "0,00 €",
		5:        "0,05 €",
		3300:     "33,00 €",
		128460:   "1 284,60 €",
		-1550:    "-15,50 €",
		12345678: "123 456,78 €",
	}
	for cents, want := range cases {
		if got := FormatEuros(cents); got != want {
			t.Errorf("FormatEuros(%d) = %q, want %q", cents, got, want)
		}
	}
}

func TestPoweredByURL(t *testing.T) {
	got := PoweredByURL("nonna-lucia", "booking_confirmation")
	want := "https://welloresto.fr/?utm_campaign=nonna-lucia&utm_content=booking_confirmation&utm_medium=powered_by&utm_source=email"
	if got != want {
		t.Errorf("PoweredByURL = %q, want %q", got, want)
	}
	if got := PoweredByURL(" ", ""); got != "https://welloresto.fr/?utm_medium=powered_by&utm_source=email" {
		t.Errorf("PoweredByURL sans slug ni mail = %q", got)
	}
}

// Les mails envoyés au nom d'un établissement finissent par « Propulsé par
// Wello Resto », lien suivi vers la vitrine ; plus aucune carte « pièce
// jointe » ni ancien cadre (bandeau, Georgia, emoji).
func TestClientFooterAndNoLegacyFrame(t *testing.T) {
	fixtures := templateFixtures()
	clientMails := []string{
		"booking_confirmation.html", "booking_reminder.html", "booking_modification.html",
		"booking_cancellation.html", "booking_reconfirmation.html", "booking_post_visit.html",
		"waitlist_available.html", "scannorder_payout.html", "customer_refund.html",
		"invoice_email.html", "planning_week_published.html", "review_request.html",
		"booking_guarantee_charged.html", "booking_guarantee_payment_link.html",
	}
	for _, name := range clientMails {
		html, err := RenderTemplate(name, fixtures[name])
		if err != nil {
			t.Fatalf("%s : %v", name, err)
		}
		if !strings.Contains(html, "Propulsé par") || !strings.Contains(html, WelloMarkURL) {
			t.Errorf("%s : pied « Propulsé par Wello Resto » absent", name)
		}
		mail := strings.TrimSuffix(name, ".html")
		if !strings.Contains(html, "utm_content="+mail) {
			t.Errorf("%s : le lien de la vitrine ne porte pas utm_content=%s", name, mail)
		}
	}
	for name, data := range fixtures {
		html, err := RenderTemplate(name, data)
		if err != nil {
			t.Fatalf("%s : %v", name, err)
		}
		for _, legacy := range []string{"Envoyé avec Wello Resto", "Georgia", "&#128274;", "&#128197;", ">PDF<"} {
			if strings.Contains(html, legacy) {
				t.Errorf("%s contient encore %q (ancien cadre)", name, legacy)
			}
		}
	}
}

// Sans logo, l'en-tête d'un mail client affiche les initiales à la couleur de
// l'établissement ; avec logo, l'image.
func TestMerchantHeadLogoOrInitials(t *testing.T) {
	data := templateFixtures()["booking_post_visit.html"].(BookingPostVisitData)
	html, err := RenderTemplate("booking_post_visit.html", data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `src="https://example.com/logo.png"`) {
		t.Error("logo de l'établissement absent")
	}
	data.Brand = NewMerchantBrand("Croq'O Pizzas", "", "#c8102e", "")
	html, err = RenderTemplate("booking_post_visit.html", data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, ">CP</td>") || !strings.Contains(html, "background-color:#c8102e") {
		t.Error("initiales sur la couleur de l'établissement absentes")
	}
}

// Confirmation d'une réservation avec empreinte bancaire : carte et politique
// acceptée ; sans empreinte, aucun bloc.
func TestBookingConfirmationGuaranteeBlock(t *testing.T) {
	data := templateFixtures()["booking_confirmation.html"].(BookingMessageData)
	html, err := RenderTemplate("booking_confirmation.html", data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "Empreinte bancaire") {
		t.Error("bloc d'empreinte affiché sans empreinte")
	}
	data.GuaranteePolicy = "En cas d'absence, des frais de 20,00 € pourront être prélevés sur cette carte."
	data.GuaranteeCard = "Visa •••• 4242"
	html, err = RenderTemplate("booking_confirmation.html", data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Empreinte bancaire · Visa •••• 4242", "des frais de 20,00 €"} {
		if !strings.Contains(html, want) {
			t.Errorf("rendu sans %q", want)
		}
	}
}

func TestReviewRequestTemplate(t *testing.T) {
	data := templateFixtures()["review_request.html"].(ReviewRequestEmailData)
	html, err := RenderTemplate("review_request.html", data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Merci pour votre commande, Camille",
		`href="https://search.google.com/local/writereview?placeid=ChIJN1t_tDeuEmsRUsoyG83frY4"`,
		"Laisser un avis sur Google",
		`href="https://scannorder.welloresto.fr/desinscription/avis/abc"`,
		"Ne plus recevoir ces e-mails",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("rendu sans %q", want)
		}
	}
	if strings.Contains(html, "e-mail de test") {
		t.Error("avis de test affiché hors test")
	}

	data.CustomerName = ""
	html, err = RenderTemplate("review_request.html", data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, ">Merci pour votre commande<") {
		t.Error("variante sans prénom incorrecte")
	}
}

func TestOpsAlertSubject(t *testing.T) {
	data := OpsAlertData{Env: "prod", Groups: []OpsAlertGroup{
		{Kind: "email_send_failed", Occurrences: 1},
		{Kind: "stripe_async_failed", Occurrences: 4},
		{Kind: "panic_recovered", Occurrences: 2},
		{Kind: "email_send_failed", MerchantID: "12", Occurrences: 2},
		{Kind: "sms_send_failed", Occurrences: 1},
	}}
	want := "[WelloResto · prod] 10 alertes — stripe_async_failed, email_send_failed, panic_recovered…"
	if got := data.Subject(); got != want {
		t.Fatalf("Subject() = %q\nattendu    %q", got, want)
	}

	one := OpsAlertData{Groups: []OpsAlertGroup{{Kind: "panic_recovered", Occurrences: 1}}}
	if got, want := one.Subject(), "[WelloResto · local] 1 alerte — panic_recovered"; got != want {
		t.Fatalf("Subject() = %q, attendu %q", got, want)
	}
}
