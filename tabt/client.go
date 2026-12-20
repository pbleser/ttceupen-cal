package tabt

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Client represents a TabT SOAP API client.
type Client struct {
	endpoint   string
	httpClient *http.Client
}

// ClientOptions allows customising client settings.
type ClientOptions struct {
	Endpoint    string
	InsecureTLS bool
	Timeout     time.Duration
}

// NewClient creates a new TabT API client.
func NewClient(opts ClientOptions) (*Client, error) {
	if opts.Endpoint == "" {
		opts.Endpoint = "https://api.aftt.be/0.7/"
	}
	if opts.Timeout == 0 {
		opts.Timeout = 30 * time.Second
	}

	u, err := url.Parse(opts.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint URL: %w", err)
	}

	tlsConfig := &tls.Config{}
	if opts.InsecureTLS {
		tlsConfig.InsecureSkipVerify = true
	} else if u.Hostname() == "api.aftt.be" {
		// The certificate presented by 148.251.185.2 is issued for api.vttl.be.
		// Using ServerName="api.vttl.be" validates the TLS chain legitimately,
		// while the HTTP Host header ensures Apache routes to the aftt database.
		tlsConfig.ServerName = "api.vttl.be"
	}

	transport := &http.Transport{
		TLSClientConfig: tlsConfig,
	}

	httpClient := &http.Client{
		Timeout:   opts.Timeout,
		Transport: transport,
	}

	return &Client{
		endpoint:   opts.Endpoint,
		httpClient: httpClient,
	}, nil
}

// Call executes a SOAP call for a given action and request payload.
func (c *Client) Call(ctx context.Context, action string, requestPayload interface{}, responsePayload interface{}) error {
	envelope := soapEnvelopeRequest{
		SoapEnv: "http://schemas.xmlsoap.org/soap/envelope/",
		Tab:     "http://api.frenoy.net/TabTAPI",
		Body: soapBodyRequest{
			Payload: requestPayload,
		},
	}

	buf, err := xml.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal SOAP envelope: %w", err)
	}

	reqBody := append([]byte(xml.Header), buf...)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return fmt.Errorf("failed to create HTTP request: %w", err)
	}

	u, _ := url.Parse(c.endpoint)
	if u != nil && u.Host != "" {
		req.Host = u.Host
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", action)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("SOAP request error (%s): %w", action, err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read SOAP response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("SOAP request returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var envResp soapEnvelopeResponse
	if err := xml.Unmarshal(bodyBytes, &envResp); err != nil {
		return fmt.Errorf("failed to unmarshal SOAP envelope: %w", err)
	}

	if err := xml.Unmarshal(envResp.Body.Content, responsePayload); err != nil {
		return fmt.Errorf("failed to unmarshal SOAP body content into target: %w", err)
	}

	return nil
}
