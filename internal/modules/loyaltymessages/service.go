package loyaltymessages

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/nyaruka/phonenumbers"
	"go.uber.org/zap"

	"welloresto-api/internal/helpers"
	"welloresto-api/internal/infrastructure/mailer"
	"welloresto-api/internal/models"
)

// Mailer : envoi synchrone de l'e-mail (brevo_mailer.SendLoyaltyMessage).
type Mailer interface {
	SendLoyaltyMessage(to string, data mailer.LoyaltyMessageEmailData) (string, error)
}

// SMSSender : SMS au client de l'établissement, compté sur sa consommation
// (merchantsms.Service.SendTransactional, refusé si ses SMS sont coupés).
type SMSSender interface {
	SendTransactional(ctx context.Context, merchantID, phone, message string) error
}

// BrandResolver : identité de l'établissement dans ses mails (merchantbrand).
type BrandResolver interface {
	Resolve(ctx context.Context, merchantID, name string) mailer.MerchantBrand
}

type store interface {
	GetSettings(ctx context.Context, merchantID string) (Settings, bool, string, error)
	SaveSettings(ctx context.Context, merchantID string, s Settings) error
	ListDue(ctx context.Context, kind string, now time.Time, limit int) ([]dueReward, error)
	SentSince(ctx context.Context, merchantID, customerID string, since time.Time) (bool, error)
	Record(ctx context.Context, row messageRow, now time.Time) (int64, error)
	Finish(ctx context.Context, id int64, status, messageID string, sentAt *time.Time) error
	GetByToken(ctx context.Context, token string) (*tokenInfo, error)
	SetConsent(ctx context.Context, merchantID, customerID string, consent bool) error
	MerchantName(ctx context.Context, merchantID string) (string, error)
}

type Service struct {
	repo    store
	mail    Mailer    // nil : pas d'e-mail
	sms     SMSSender // nil : pas de SMS
	brands  BrandResolver
	baseURL string // adresse publique de ScanNOrder (lien « ne plus recevoir »)
	log     *zap.Logger
	now     func() time.Time
}

func NewService(repo *Repository, mail Mailer, sms SMSSender, brands BrandResolver, scannorderBaseURL string, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{
		repo: repo, mail: mail, sms: sms, brands: brands,
		baseURL: strings.TrimRight(scannorderBaseURL, "/"),
		log:     log, now: time.Now,
	}
}

// tokenPattern : jeton du lien « ne plus recevoir » des e-mails (16 octets en
// base64url). Un SMS n'a pas de lien : son jeton ne sert qu'à l'unicité.
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{20,64}$`)

func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// stopURL : page ScanNOrder « ne plus recevoir » des e-mails, hors slug
// (elle fonctionne pour un établissement sans ScanNOrder).
func (s *Service) stopURL(token string) string {
	return s.baseURL + "/stop/" + url.PathEscape(token)
}

// validEmail : adresse en minuscules, "" si invalide.
func validEmail(raw string) string {
	e := strings.ToLower(strings.TrimSpace(raw))
	if e == "" || strings.ContainsAny(e, " \t\r\n<>") {
		return ""
	}
	addr, err := mail.ParseAddress(e)
	if err != nil || addr.Address != e || !strings.Contains(e[strings.LastIndex(e, "@")+1:], ".") {
		return ""
	}
	return e
}

// mobile : numéro mobile au format international, "" sinon (pas de SMS vers
// un fixe).
func mobile(raw string) string {
	normalized := helpers.NormalizePhoneNumber(raw, "FR")
	num, err := phonenumbers.Parse(normalized, "FR")
	if err != nil || !phonenumbers.IsValidNumber(num) {
		return ""
	}
	switch phonenumbers.GetNumberType(num) {
	case phonenumbers.MOBILE, phonenumbers.FIXED_LINE_OR_MOBILE:
		return phonenumbers.Format(num, phonenumbers.E164)
	}
	return ""
}

// Settings : réglages et disponibilité des canaux, pour le back-office.
func (s *Service) Settings(ctx context.Context, merchantID string) (SettingsView, error) {
	settings, smsAvailable, sender, err := s.repo.GetSettings(ctx, merchantID)
	if err != nil {
		return SettingsView{}, err
	}
	return SettingsView{
		Settings:       settings,
		SMSAvailable:   smsAvailable && s.sms != nil,
		SMSSenderName:  sender,
		EmailAvailable: s.mail != nil && s.baseURL != "",
	}, nil
}

// SaveSettings enregistre les réglages et les renvoie.
func (s *Service) SaveSettings(ctx context.Context, merchantID string, settings Settings) (SettingsView, error) {
	if err := settings.Validate(); err != nil {
		return SettingsView{}, err
	}
	if err := s.repo.SaveSettings(ctx, merchantID, settings); err != nil {
		return SettingsView{}, err
	}
	return s.Settings(ctx, merchantID)
}

// Run envoie les annonces puis les rappels dus. Un message en échec n'est pas
// retenté (le client ne doit jamais en recevoir deux) ; hors plage horaire ou
// sous le plafond de fréquence, la récompense attend le passage suivant.
func (s *Service) Run(ctx context.Context) (RunResult, error) {
	var res RunResult
	if !s.emailReady() && s.sms == nil {
		return res, ErrNotConfigured
	}
	now := s.now()
	for _, kind := range []string{KindAnnouncement, KindReminder} {
		due, err := s.repo.ListDue(ctx, kind, now, batchSize)
		if err != nil {
			return res, fmt.Errorf("%s: %w", kind, err)
		}
		groups := groupByCustomer(due)
		// Lot plein : les récompenses du dernier client peuvent continuer au
		// lot suivant ; il attend le passage suivant pour recevoir un seul
		// message.
		if len(due) >= batchSize && len(groups) > 1 {
			groups = groups[:len(groups)-1]
		}
		for _, group := range groups {
			status, err := s.handle(ctx, kind, group, now)
			first := group[0]
			switch {
			case err != nil:
				res.Failed++
				s.log.Warn("message de fidélité non envoyé", zap.String("kind", kind),
					zap.String("merchant_id", first.MerchantID), zap.String("customer_id", first.CustomerID), zap.Error(err))
			case status == StatusSent:
				res.Sent++
			case status != "":
				res.Skipped++
			}
		}
	}
	return res, nil
}

// groupByCustomer regroupe les récompenses d'un même client d'un même
// établissement (la liste est triée par établissement et client).
func groupByCustomer(due []dueReward) [][]dueReward {
	var out [][]dueReward
	for _, d := range due {
		n := len(out)
		if n > 0 && out[n-1][0].MerchantID == d.MerchantID && out[n-1][0].CustomerID == d.CustomerID {
			out[n-1] = append(out[n-1], d)
			continue
		}
		out = append(out, []dueReward{d})
	}
	return out
}

// emailReady : e-mail possible (mailer et adresse ScanNOrder du lien « ne
// plus recevoir »).
func (s *Service) emailReady() bool {
	return s.mail != nil && s.baseURL != ""
}

// channelFor choisit le canal : SMS si l'établissement l'a activé (fidélité
// et SMS de l'établissement) et que le client a un mobile, sinon e-mail.
func (s *Service) channelFor(c dueReward) (channel, to string) {
	if c.SMSEnabled && c.MerchantSMS && s.sms != nil {
		if phone := mobile(c.Phone); phone != "" {
			return ChannelSMS, phone
		}
	}
	if s.emailReady() && !c.StaffEmail {
		if email := validEmail(c.Email); email != "" {
			return ChannelEmail, email
		}
	}
	return "", ""
}

// handle traite le message d'un client et renvoie le statut écrit ("" si le
// message attend le passage suivant).
func (s *Service) handle(ctx context.Context, kind string, rewards []dueReward, now time.Time) (string, error) {
	c := rewards[0]
	loc := location(c.Timezone)
	if !sendingHours(now, loc) {
		return "", nil
	}
	if kind == KindReminder {
		recent, err := s.repo.SentSince(ctx, c.MerchantID, c.CustomerID, now.Add(-FrequencyCap))
		if err != nil {
			return "", err
		}
		if recent {
			return "", nil
		}
	}
	token, err := newToken()
	if err != nil {
		return "", err
	}
	row := messageRow{MerchantID: c.MerchantID, CustomerID: c.CustomerID, Kind: kind, Token: token}
	for _, r := range rewards {
		row.RewardIDs = append(row.RewardIDs, r.RewardID)
	}

	if !c.Consent || c.Brand != models.BrandWelloResto {
		row.Status = StatusSkippedNoConsent
		_, err := s.repo.Record(ctx, row, now)
		return row.Status, err
	}
	channel, to := s.channelFor(c)
	if channel == "" {
		row.Status = StatusSkippedNoContact
		_, err := s.repo.Record(ctx, row, now)
		return row.Status, err
	}

	// La ligne et le marquage des récompenses précèdent l'envoi : un message
	// resté « pending » (arrêt brutal) n'est jamais renvoyé.
	row.Channel, row.Status = channel, StatusPending
	id, err := s.repo.Record(ctx, row, now)
	if err != nil {
		return "", err
	}

	var messageID string
	var sendErr error
	if channel == ChannelSMS {
		sendErr = s.sms.SendTransactional(ctx, c.MerchantID, to, smsText(kind, c.MerchantName, rewards, loc))
	} else {
		data := emailContent(kind, c.FirstName, c.MerchantName, rewards, loc)
		data.Brand = s.brand(ctx, c.MerchantID, c.MerchantName)
		data.UnsubscribeURL = s.stopURL(token)
		messageID, sendErr = s.mail.SendLoyaltyMessage(to, data)
	}
	if sendErr != nil {
		if err := s.repo.Finish(ctx, id, StatusFailed, "", nil); err != nil {
			s.log.Error("message de fidélité : statut failed non écrit", zap.Int64("id", id), zap.Error(err))
		}
		return "", fmt.Errorf("envoi %s: %w", channel, sendErr)
	}
	sentAt := s.now()
	if err := s.repo.Finish(ctx, id, StatusSent, messageID, &sentAt); err != nil {
		// Message parti, ligne restée pending : jamais renvoyé, compté comme envoyé.
		s.log.Error("message de fidélité envoyé mais statut non écrit", zap.Int64("id", id), zap.Error(err))
	}
	return StatusSent, nil
}

func (s *Service) brand(ctx context.Context, merchantID, name string) mailer.MerchantBrand {
	if s.brands != nil {
		return s.brands.Resolve(ctx, merchantID, name)
	}
	return mailer.NewMerchantBrand(name, "", "", "")
}

// SendTest envoie à l'utilisateur connecté une annonce d'exemple, marquée
// « test ». Rien n'est enregistré.
func (s *Service) SendTest(ctx context.Context, merchantID, to string) error {
	if s.mail == nil || s.baseURL == "" {
		return ErrNotConfigured
	}
	to = validEmail(to)
	if to == "" {
		return ErrMissingRecipient
	}
	name, err := s.repo.MerchantName(ctx, merchantID)
	if err != nil {
		return err
	}
	loc := location("Europe/Paris")
	expires := s.now().AddDate(0, 0, 90)
	sample := []dueReward{{RewardType: "free_product", StepLabel: "Dessert offert", ExpiresAt: &expires}}
	data := emailContent(KindAnnouncement, "", name, sample, loc)
	data.Brand = s.brand(ctx, merchantID, name)
	data.UnsubscribeURL = s.stopURL("exemple")
	data.TestNotice = "E-mail de test : vos clients consentants reçoivent le même, avec leur prénom et leurs récompenses, " +
		"dans le quart d'heure qui suit l'émission d'une récompense (du lundi au samedi, de 9 h à 20 h)."
	_, err = s.mail.SendLoyaltyMessage(to, data)
	return err
}

func (s *Service) byToken(ctx context.Context, token string) (*tokenInfo, error) {
	if !tokenPattern.MatchString(token) {
		return nil, models.ErrNotFound
	}
	return s.repo.GetByToken(ctx, token)
}

// Info : établissement et état du consentement, pour la page publique.
func (s *Service) Info(ctx context.Context, token string) (*PublicInfo, error) {
	info, err := s.byToken(ctx, token)
	if err != nil {
		return nil, err
	}
	brand := s.brand(ctx, info.MerchantID, info.MerchantName)
	return &PublicInfo{
		MerchantName: info.MerchantName,
		LogoURL:      brand.LogoURL,
		Color:        brand.Color,
		TextColor:    brand.TextColor,
		OptedOut:     !info.Consent,
	}, nil
}

// SetOptOut retire (ou rend, pour annuler une erreur) le consentement de la
// fiche du client chez l'établissement du jeton : plus aucun message de
// fidélité ni de campagne de cet établissement.
func (s *Service) SetOptOut(ctx context.Context, token string, optedOut bool) (*PublicInfo, error) {
	info, err := s.byToken(ctx, token)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetConsent(ctx, info.MerchantID, info.CustomerID, !optedOut); err != nil {
		return nil, err
	}
	return s.Info(ctx, token)
}

// IsConfigError : erreur de configuration (journalisée une fois par passage).
func IsConfigError(err error) bool {
	return errors.Is(err, ErrNotConfigured)
}
