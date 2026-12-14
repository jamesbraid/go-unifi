// Code generated from the controller schema in the capture lock
// DO NOT EDIT.

package settings

import (
	"encoding/json"
	"fmt"

	"github.com/ubiquiti-community/go-unifi/unifi/types"
)

type GuestAccess struct {
	BaseSetting

	AllowedSubnet           string `json:"allowed_subnet_,omitempty"`
	Auth                    string `json:"auth,omitempty"`     // none|hotspot|custom
	AuthUrl                 string `json:"auth_url,omitempty"` // ^[^\x00-\x1F\x7F]*$
	AuthorizeLoginid        string `json:"x_authorize_loginid,omitempty"`
	AuthorizeTransactionkey string `json:"x_authorize_transactionkey,omitempty"`
	AuthorizeUseSandbox     bool   `json:"authorize_use_sandbox"`
	CustomIP                string `json:"custom_ip"` // ^(([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])\.){3}([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])$|^$
	// Only on UniFi Network 11.1.61 and later.
	DataLimitSlowdownEnabled bool   `json:"data_limit_slowdown_enabled"`
	EcEnabled                bool   `json:"ec_enabled"`
	Expire                   string `json:"expire,omitempty"`        // [\d]+|custom
	ExpireNumber             *int64 `json:"expire_number,omitempty"` // ^[1-9][0-9]{0,5}|1000000$
	ExpireUnit               *int64 `json:"expire_unit,omitempty"`   // 1|60|1440
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationCustomFields []SettingGuestAccessExternalAuthorizationCustomFields `json:"external_authorization_custom_fields,omitempty"`
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationEnabled bool `json:"external_authorization_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationFirstNameEnabled bool `json:"external_authorization_first_name_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationLastNameEnabled bool `json:"external_authorization_last_name_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationRoomNumberEnabled bool `json:"external_authorization_room_number_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationSecret string `json:"x_external_authorization_secret"` // ^whsec_[A-Za-z0-9_-]{32,64}$|^$
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationTimeoutMessage string `json:"external_authorization_timeout_message,omitempty"` // ^[^\x00-\x1F\x7F]{0,500}$
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationTimeoutSeconds *int64 `json:"external_authorization_timeout_seconds,omitempty"` // ^([5-9]|[1-5][0-9]|60)$
	// Only on UniFi Network 11.1.61 and later.
	ExternalAuthorizationUrl string `json:"x_external_authorization_url"` // ^https://[^\x00-\x20\x7F]{1,2000}$|^$
	FacebookAppID            string `json:"facebook_app_id,omitempty"`
	FacebookAppSecret        string `json:"x_facebook_app_secret,omitempty"`
	FacebookEnabled          bool   `json:"facebook_enabled"`
	FacebookScopeEmail       bool   `json:"facebook_scope_email"`
	Gateway                  string `json:"gateway,omitempty"` // paypal|stripe|authorize|quickpay|merchantwarrior|ippay
	GoogleClientID           string `json:"google_client_id,omitempty"`
	GoogleClientSecret       string `json:"x_google_client_secret,omitempty"`
	GoogleDomain             string `json:"google_domain,omitempty"`
	GoogleEnabled            bool   `json:"google_enabled"`
	GoogleScopeEmail         bool   `json:"google_scope_email"`
	// Only on UniFi Network 11.1.61 and later.
	GuestDataWebhookConsentRequired bool `json:"guest_data_webhook_consent_required"`
	// Only on UniFi Network 11.1.61 and later.
	GuestDataWebhookEnabled bool `json:"guest_data_webhook_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	GuestDataWebhookSecret string `json:"x_guest_data_webhook_secret"` // ^whsec_[A-Za-z0-9_-]{32,64}$|^$
	// Only on UniFi Network 11.1.61 and later.
	GuestDataWebhookSigningEnabled bool `json:"guest_data_webhook_signing_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	GuestDataWebhookUrl          string `json:"x_guest_data_webhook_url"` // ^https://[^\x00-\x20\x7F]{1,2000}$|^$
	IPpayTerminalid              string `json:"x_ippay_terminalid,omitempty"`
	IPpayUseSandbox              bool   `json:"ippay_use_sandbox"`
	MerchantwarriorApikey        string `json:"x_merchantwarrior_apikey,omitempty"`
	MerchantwarriorApipassphrase string `json:"x_merchantwarrior_apipassphrase,omitempty"`
	MerchantwarriorMerchantuuid  string `json:"x_merchantwarrior_merchantuuid,omitempty"`
	MerchantwarriorUseSandbox    bool   `json:"merchantwarrior_use_sandbox"`
	Password                     string `json:"x_password,omitempty"`
	PasswordEnabled              bool   `json:"password_enabled"`
	PaymentEnabled               bool   `json:"payment_enabled"`
	PaypalPassword               string `json:"x_paypal_password,omitempty"`
	PaypalSignature              string `json:"x_paypal_signature,omitempty"`
	PaypalUseSandbox             bool   `json:"paypal_use_sandbox"`
	PaypalUsername               string `json:"x_paypal_username,omitempty"`
	// Only on UniFi Network 11.1.61 and later.
	PersonalWifiPasswordChangeEnabled bool `json:"personal_wifi_password_change_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	PersonalWifiPasswordEnabled bool `json:"personal_wifi_password_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	PersonalWifiPasswordIsolateGuests bool `json:"personal_wifi_password_isolate_guests"`
	// Only on UniFi Network 11.1.61 and later.
	PersonalWifiPasswordNetworkID string `json:"personal_wifi_password_network_id"` // ^[0-9a-fA-F-]{24,36}$|^$
	// Only on UniFi Network 11.1.61 and later.
	PersonalWifiPasswordWLANID string `json:"personal_wifi_password_wlan_id"` // ^[0-9a-fA-F-]{24,36}$|^$
	// Only on UniFi Network 11.1.61 and later.
	PersonalWifiPasswordWebhookEnabled bool   `json:"personal_wifi_password_webhook_enabled"`
	PortalCustomized                   bool   `json:"portal_customized"`
	PortalCustomizedAuthenticationText string `json:"portal_customized_authentication_text,omitempty"`
	PortalCustomizedBgColor            string `json:"portal_customized_bg_color"` // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	PortalCustomizedBgImageEnabled     bool   `json:"portal_customized_bg_image_enabled"`
	PortalCustomizedBgImageFilename    string `json:"portal_customized_bg_image_filename,omitempty"`
	PortalCustomizedBgImageTile        bool   `json:"portal_customized_bg_image_tile"`
	PortalCustomizedBgType             string `json:"portal_customized_bg_type,omitempty"`     // color|image|gallery
	PortalCustomizedBoxColor           string `json:"portal_customized_box_color"`             // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	PortalCustomizedBoxLinkColor       string `json:"portal_customized_box_link_color"`        // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	PortalCustomizedBoxOpacity         *int64 `json:"portal_customized_box_opacity,omitempty"` // ^[1-9][0-9]?$|^100$|^$
	PortalCustomizedBoxRADIUS          *int64 `json:"portal_customized_box_radius,omitempty"`  // [0-9]|[1-4][0-9]|50
	PortalCustomizedBoxTextColor       string `json:"portal_customized_box_text_color"`        // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	PortalCustomizedButtonColor        string `json:"portal_customized_button_color"`          // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	PortalCustomizedButtonText         string `json:"portal_customized_button_text,omitempty"`
	PortalCustomizedButtonTextColor    string `json:"portal_customized_button_text_color"` // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	// Only on UniFi Network 11.1.61 and later.
	PortalCustomizedCollectEmailEnabled bool     `json:"portal_customized_collect_email_enabled"`
	PortalCustomizedLanguages           []string `json:"portal_customized_languages,omitempty"` // ^[a-z]{2}([_-][a-zA-Z]{2,4})*$
	PortalCustomizedLinkColor           string   `json:"portal_customized_link_color"`          // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	PortalCustomizedLogoEnabled         bool     `json:"portal_customized_logo_enabled"`
	PortalCustomizedLogoFilename        string   `json:"portal_customized_logo_filename,omitempty"`
	PortalCustomizedLogoPosition        string   `json:"portal_customized_logo_position,omitempty"` // left|center|right
	PortalCustomizedLogoSize            *int64   `json:"portal_customized_logo_size,omitempty"`     // 6[4-9]|[7-9][0-9]|1[0-8][0-9]|19[0-2]
	// Only on UniFi Network 11.1.61 and later.
	PortalCustomizedMarketingOptInEnabled bool `json:"portal_customized_marketing_opt_in_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	PortalCustomizedPoweredByEnabled       bool     `json:"portal_customized_powered_by_enabled"`
	PortalCustomizedSuccessText            string   `json:"portal_customized_success_text,omitempty"`
	PortalCustomizedTextColor              string   `json:"portal_customized_text_color"` // ^#[a-zA-Z0-9]{6}$|^#[a-zA-Z0-9]{3}$|^$
	PortalCustomizedTitle                  string   `json:"portal_customized_title,omitempty"`
	PortalCustomizedTos                    string   `json:"portal_customized_tos,omitempty"`
	PortalCustomizedTosEnabled             bool     `json:"portal_customized_tos_enabled"`
	PortalCustomizedUnsplashAuthorName     string   `json:"portal_customized_unsplash_author_name,omitempty"`
	PortalCustomizedUnsplashAuthorUsername string   `json:"portal_customized_unsplash_author_username,omitempty"`
	PortalCustomizedWelcomeText            string   `json:"portal_customized_welcome_text,omitempty"`
	PortalCustomizedWelcomeTextEnabled     bool     `json:"portal_customized_welcome_text_enabled"`
	PortalCustomizedWelcomeTextPosition    string   `json:"portal_customized_welcome_text_position,omitempty"` // under_logo|above_boxes
	PortalEnabled                          bool     `json:"portal_enabled"`
	PortalHostname                         string   `json:"portal_hostname"` // ^[a-zA-Z0-9.-]+$|^$
	PortalUseHostname                      bool     `json:"portal_use_hostname"`
	QuickpayAgreementid                    string   `json:"x_quickpay_agreementid,omitempty"`
	QuickpayApikey                         string   `json:"x_quickpay_apikey,omitempty"`
	QuickpayMerchantid                     string   `json:"x_quickpay_merchantid,omitempty"`
	QuickpayTestmode                       bool     `json:"quickpay_testmode"`
	RADIUSAuthType                         string   `json:"radius_auth_type,omitempty"` // chap|mschapv2
	RADIUSDisconnectEnabled                bool     `json:"radius_disconnect_enabled"`
	RADIUSDisconnectPort                   *int64   `json:"radius_disconnect_port,omitempty"` // [1-9][0-9]{0,3}|[1-5][0-9]{4}|[6][0-4][0-9]{3}|[6][5][0-4][0-9]{2}|[6][5][5][0-2][0-9]|[6][5][5][3][0-5]
	RADIUSEnabled                          bool     `json:"radius_enabled"`
	RADIUSProfileID                        string   `json:"radiusprofile_id,omitempty"`
	RedirectEnabled                        bool     `json:"redirect_enabled"`
	RedirectHttps                          bool     `json:"redirect_https"`
	RedirectToHttps                        bool     `json:"redirect_to_https"`
	RedirectUrl                            string   `json:"redirect_url,omitempty"`
	RestrictedDNSEnabled                   bool     `json:"restricted_dns_enabled"`
	RestrictedDNSServers                   []string `json:"restricted_dns_servers,omitempty"` // ^(([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])\.){3}([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])$|^$
	RestrictedSubnet                       string   `json:"restricted_subnet_,omitempty"`
	StripeApiKey                           string   `json:"x_stripe_api_key,omitempty"`
	VoucherCustomized                      bool     `json:"voucher_customized"`
	VoucherEnabled                         bool     `json:"voucher_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	WalledGardenLinkEnabled bool `json:"walled_garden_link_enabled"`
	// Only on UniFi Network 11.1.61 and later.
	WalledGardenLinkText string `json:"walled_garden_link_text,omitempty"` // ^[^\x00-\x1F\x7F]{0,100}$
	// Only on UniFi Network 11.1.61 and later.
	WalledGardenLinkUrl string `json:"walled_garden_link_url,omitempty"` // ^[^\x00-\x1F\x7F]{0,2048}$
	WechatAppID         string `json:"wechat_app_id,omitempty"`
	WechatAppSecret     string `json:"x_wechat_app_secret,omitempty"`
	WechatEnabled       bool   `json:"wechat_enabled"`
	WechatSecretKey     string `json:"x_wechat_secret_key,omitempty"`
	WechatShopID        string `json:"wechat_shop_id,omitempty"`
}

func (dst *GuestAccess) UnmarshalJSON(b []byte) error {
	type Alias GuestAccess
	aux := &struct {
		Expire                              types.Number  `json:"expire"`
		ExpireNumber                        *types.Number `json:"expire_number"`
		ExpireUnit                          *types.Number `json:"expire_unit"`
		ExternalAuthorizationTimeoutSeconds *types.Number `json:"external_authorization_timeout_seconds"`
		PortalCustomizedBoxOpacity          *types.Number `json:"portal_customized_box_opacity"`
		PortalCustomizedBoxRADIUS           *types.Number `json:"portal_customized_box_radius"`
		PortalCustomizedLogoSize            *types.Number `json:"portal_customized_logo_size"`
		RADIUSDisconnectPort                *types.Number `json:"radius_disconnect_port"`

		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	// First unmarshal base setting
	if err := json.Unmarshal(b, &dst.BaseSetting); err != nil {
		return fmt.Errorf("unable to unmarshal base setting: %w", err)
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}
	dst.Expire = aux.Expire.String()
	if aux.ExpireNumber != nil {
		if val, err := aux.ExpireNumber.Int64(); err == nil {
			dst.ExpireNumber = &val
		} else if string(*aux.ExpireNumber) == "" {
			var zero int64
			dst.ExpireNumber = &zero
		}
	}
	if aux.ExpireUnit != nil {
		if val, err := aux.ExpireUnit.Int64(); err == nil {
			dst.ExpireUnit = &val
		} else if string(*aux.ExpireUnit) == "" {
			var zero int64
			dst.ExpireUnit = &zero
		}
	}
	if aux.ExternalAuthorizationTimeoutSeconds != nil {
		if val, err := aux.ExternalAuthorizationTimeoutSeconds.Int64(); err == nil {
			dst.ExternalAuthorizationTimeoutSeconds = &val
		} else if string(*aux.ExternalAuthorizationTimeoutSeconds) == "" {
			var zero int64
			dst.ExternalAuthorizationTimeoutSeconds = &zero
		}
	}
	if aux.PortalCustomizedBoxOpacity != nil {
		if val, err := aux.PortalCustomizedBoxOpacity.Int64(); err == nil {
			dst.PortalCustomizedBoxOpacity = &val
		} else if string(*aux.PortalCustomizedBoxOpacity) == "" {
			var zero int64
			dst.PortalCustomizedBoxOpacity = &zero
		}
	}
	if aux.PortalCustomizedBoxRADIUS != nil {
		if val, err := aux.PortalCustomizedBoxRADIUS.Int64(); err == nil {
			dst.PortalCustomizedBoxRADIUS = &val
		} else if string(*aux.PortalCustomizedBoxRADIUS) == "" {
			var zero int64
			dst.PortalCustomizedBoxRADIUS = &zero
		}
	}
	if aux.PortalCustomizedLogoSize != nil {
		if val, err := aux.PortalCustomizedLogoSize.Int64(); err == nil {
			dst.PortalCustomizedLogoSize = &val
		} else if string(*aux.PortalCustomizedLogoSize) == "" {
			var zero int64
			dst.PortalCustomizedLogoSize = &zero
		}
	}
	if aux.RADIUSDisconnectPort != nil {
		if val, err := aux.RADIUSDisconnectPort.Int64(); err == nil {
			dst.RADIUSDisconnectPort = &val
		} else if string(*aux.RADIUSDisconnectPort) == "" {
			var zero int64
			dst.RADIUSDisconnectPort = &zero
		}
	}

	return nil
}

type SettingGuestAccessExternalAuthorizationCustomFields struct {
	ID       string `json:"id,omitempty"`
	Label    string `json:"label,omitempty"`
	Required bool   `json:"required"`
}

func (dst *SettingGuestAccessExternalAuthorizationCustomFields) UnmarshalJSON(b []byte) error {
	type Alias SettingGuestAccessExternalAuthorizationCustomFields
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}

	return nil
}
