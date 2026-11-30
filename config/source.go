package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/truvity/atoom/socket"
	"github.com/truvity/atoom/source/appconfig"
	"github.com/truvity/atoom/source/file"
	"github.com/truvity/atoom/source/gen/atoom/source/v1alpha1/sourcev1alpha1connect"
)

// SourceOptions choose where the documents come from: exactly one of ConfigDir and AppConfig (record 0020).
type SourceOptions struct {
	// ConfigDir is the directory of `--config-dir`: atoom's Go source/file, which serves `<name>.jws`.
	ConfigDir string
	// AppConfig is `--source-appconfig APP/ENV`: atoom's Go source/appconfig over that application and environment, each document
	// the configuration profile of its name.
	AppConfig string
	// AppConfigAPI is the AppConfig data client (*appconfigdata.Client is one). Required with AppConfig: the host makes it from its
	// own AWS configuration.
	AppConfigAPI appconfig.API
}

// baseURL is any base URL: the in-process transport reaches the one handler whatever the host.
const baseURL = "http://source"

// ErrSource is a choice of source that is not exactly one.
var ErrSource = errors.New("config: exactly one source: a config directory or an AppConfig application and environment")

// OpenSource links the chosen driver in the process and returns the client of its source port, and the function that stops it.
func OpenSource(o SourceOptions) (sourcev1alpha1connect.SourceServiceClient, func(), error) {
	if (o.ConfigDir == "") == (o.AppConfig == "") {
		return nil, nil, ErrSource
	}
	switch {
	case o.ConfigDir != "":
		d, err := file.Open(o.ConfigDir)
		if err != nil {
			return nil, nil, fmt.Errorf("config: the config directory: %w", err)
		}
		svc, err := file.New(file.Options{Dir: d})
		if err != nil {
			_ = d.Close()
			return nil, nil, fmt.Errorf("config: the config directory: %w", err)
		}
		p, h := svc.Handler()
		hc, stop := socket.InProcess(p, h)
		return sourcev1alpha1connect.NewSourceServiceClient(hc, baseURL), func() { stop(); _ = d.Close() }, nil
	default:
		app, env, ok := strings.Cut(o.AppConfig, "/")
		if !ok || app == "" || env == "" || strings.Contains(env, "/") {
			return nil, nil, errors.New("config: the AppConfig source is APP/ENV")
		}
		if o.AppConfigAPI == nil {
			return nil, nil, errors.New("config: the AppConfig source needs an AppConfig data client")
		}
		svc, err := appconfig.New(appconfig.Options{AppConfig: o.AppConfigAPI, Application: app, Environment: env})
		if err != nil {
			return nil, nil, fmt.Errorf("config: the AppConfig source: %w", err)
		}
		p, h := svc.Handler()
		hc, stop := socket.InProcess(p, h)
		return sourcev1alpha1connect.NewSourceServiceClient(hc, baseURL), stop, nil
	}
}
