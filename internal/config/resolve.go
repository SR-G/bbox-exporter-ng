package config

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
)

func SelectDialIP(
	ctx context.Context,
	boxURL, explicitAddress, fallbackAddress string,
	lookupHost func(context.Context, string) ([]string, error),
) (string, bool, error) {
	if explicitAddress != "" {
		return explicitAddress, false, nil
	}

	parsedURL, err := url.Parse(boxURL)
	if err != nil || parsedURL.Hostname() == "" {
		return "", false, errors.New("Bbox URL must include a hostname")
	}
	host := parsedURL.Hostname()
	if net.ParseIP(host) != nil {
		return "", false, nil
	}

	addresses, lookupErr := lookupHost(ctx, host)
	if lookupErr == nil && len(addresses) > 0 {
		return "", false, nil
	}
	if lookupErr == nil {
		lookupErr = errors.New("hostname resolved to no addresses")
	}
	if fallbackAddress == "" {
		return "", false, fmt.Errorf("resolve Bbox hostname %q: %w", host, lookupErr)
	}
	return fallbackAddress, true, nil
}
