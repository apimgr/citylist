package config

import (
	"errors"
	"flag"
	"io"
	"os"
	"strings"

	"github.com/apimgr/citylist/src/paths"
)

// RuntimePaths contains paths resolved before the application reads its files.
type RuntimePaths struct {
	Config string
	Data   string
	Cache  string
	Logs   string
	Backup string
	PID    string
}

// Load parses process flags and environment overrides without reading server.yml.
func Load(args []string) (ServerConfig, error) {
	configDir, dataDir, logsDir := paths.GetDefaultDirs("citylist")
	configFlag := flag.NewFlagSet("citylist", flag.ContinueOnError)
	configFlag.SetOutput(io.Discard)
	port := configFlag.String("port", "", "")
	address := configFlag.String("address", "", "")
	configPath := configFlag.String("config", "", "")
	dataPath := configFlag.String("data", "", "")
	cachePath := configFlag.String("cache", "", "")
	logsPath := configFlag.String("log", "", "")
	backupPath := configFlag.String("backup", "", "")
	pidPath := configFlag.String("pid", "", "")
	baseURL := configFlag.String("baseurl", "/", "")
	shell := configFlag.String("shell", "", "")
	language := configFlag.String("lang", "auto", "")
	color := configFlag.String("color", "auto", "")
	mode := configFlag.String("mode", "", "")
	service := configFlag.String("service", "", "")
	maintenance := configFlag.String("maintenance", "", "")
	update := configFlag.String("update", "", "")
	var includeSSL, includeData, daemon, version, status, help, debug bool
	configFlag.BoolVar(&includeSSL, "include-ssl", false, "")
	configFlag.BoolVar(&includeData, "include-data", false, "")
	configFlag.BoolVar(&daemon, "daemon", false, "")
	configFlag.BoolVar(&version, "version", false, "")
	configFlag.BoolVar(&version, "v", false, "")
	configFlag.BoolVar(&status, "status", false, "")
	configFlag.BoolVar(&help, "help", false, "")
	configFlag.BoolVar(&help, "h", false, "")
	configFlag.BoolVar(&debug, "debug", false, "")
	i2p := configFlag.String("i2p", "", "")
	parsedArgs := normalizeOptionalBoolFlag(args, "--i2p")
	if command, ok := commandHelp(parsedArgs, "shell", "service", "maintenance", "update"); ok {
		cfg := DefaultConfig().Server
		cfg.HelpRequested = true
		cfg.Language = stringFlagValue(parsedArgs, "lang", "auto")
		cfg.LocaleLanguage = localeLanguage()
		for index, arg := range parsedArgs {
			if index+1 < len(parsedArgs) && arg == "--"+command {
				switch arg {
				case "--shell":
					cfg.ShellCommand = parsedArgs[index+1]
				case "--service":
					cfg.ServiceCommand = parsedArgs[index+1]
				case "--update":
					cfg.UpdateCommand = parsedArgs[index+1]
				case "--maintenance":
					cfg.MaintenanceCommand = parsedArgs[index+1]
				}
			}
		}
		return cfg, nil
	}
	if err := configFlag.Parse(parsedArgs); err != nil {
		return ServerConfig{}, err
	}
	if flagWasSet(configFlag, "i2p") {
		if _, err := ParseBool(*i2p, false); err != nil {
			return ServerConfig{}, errors.New("--i2p must be a recognized boolean value")
		}
	}
	if *color != "auto" && *color != "yes" && *color != "no" {
		return ServerConfig{}, errors.New("--color must be auto, yes, or no")
	}
	if *configPath != "" {
		configDir = *configPath
	}
	if *port == "" {
		*port = os.Getenv("PORT")
	}
	if *address == "" {
		*address = os.Getenv("BIND_ADDRESS")
		if *address == "" {
			*address = os.Getenv("LISTEN")
		}
	}
	if *mode == "" {
		*mode = os.Getenv("MODE")
	}
	if value := os.Getenv("CONFIG_DIR"); value != "" && *configPath == "" {
		configDir = value
	}
	if *dataPath != "" {
		dataDir = *dataPath
	}
	if value := os.Getenv("DATA_DIR"); value != "" && *dataPath == "" {
		dataDir = value
	}
	if *logsPath != "" {
		logsDir = *logsPath
	}
	if value := os.Getenv("LOG_DIR"); value != "" && *logsPath == "" {
		logsDir = value
	}
	cacheDir := paths.GetCacheDir("citylist")
	if *cachePath != "" {
		cacheDir = *cachePath
	}
	defaultConfig := DefaultConfig()
	serverConfig := defaultConfig.Server
	serverConfig.CommandArgs = append([]string(nil), configFlag.Args()...)
	serverConfig.Web = defaultConfig.Web
	serverConfig.Data = defaultConfig.Data
	serverConfig.Output = defaultConfig.Output
	serverConfig.RuntimePaths = RuntimePaths{
		Config: configDir,
		Data:   dataDir,
		Cache:  cacheDir,
		Logs:   logsDir,
		Backup: paths.GetBackupDirFor("citylist", dataDir, *backupPath),
		PID:    *pidPath,
	}
	if *port != "" {
		serverConfig.Port = *port
	}
	if *address != "" {
		serverConfig.Address = *address
	}
	if configFlag.Lookup("baseurl").Value.String() != "/" {
		serverConfig.BaseURL = *baseURL
	}
	if *mode != "" {
		serverConfig.Mode = *mode
	}
	serverConfig.Language = *language
	serverConfig.LocaleLanguage = localeLanguage()
	serverConfig.ColorMode = *color
	serverConfig.ShellCommand = *shell
	serverConfig.ServiceCommand = *service
	serverConfig.MaintenanceCommand = *maintenance
	serverConfig.UpdateCommand = *update
	serverConfig.Daemonize = daemon
	serverConfig.DebugEnabled = debug
	serverConfig.VersionRequested = version
	serverConfig.StatusRequested = status
	serverConfig.HelpRequested = help
	serverConfig.IncludeSSL = includeSSL
	serverConfig.IncludeData = includeData
	serverConfig.I2PFlagValue = *i2p
	serverConfig.PortExplicit = flagWasSet(configFlag, "port")
	serverConfig.AddressExplicit = flagWasSet(configFlag, "address")
	serverConfig.BaseURLExplicit = flagWasSet(configFlag, "baseurl")
	serverConfig.DebugExplicit = flagWasSet(configFlag, "debug")
	serverConfig.UpdateExplicit = flagWasSet(configFlag, "update")
	serverConfig.I2PExplicit = flagWasSet(configFlag, "i2p")
	serverConfig.PortFromEnv = !flagWasSet(configFlag, "port") && os.Getenv("PORT") != ""
	serverConfig.AddressFromEnv = !flagWasSet(configFlag, "address") && (os.Getenv("BIND_ADDRESS") != "" || os.Getenv("LISTEN") != "")
	serverConfig.DaemonChild = os.Getenv("_DAEMON_CHILD") == "1"
	_, serverConfig.NoColor = os.LookupEnv("NO_COLOR")
	return serverConfig, nil
}

func stringFlagValue(args []string, name, fallback string) string {
	flagName := "--" + name
	for index, arg := range args {
		if strings.HasPrefix(arg, flagName+"=") {
			return strings.TrimPrefix(arg, flagName+"=")
		}
		if arg == flagName && index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
			return args[index+1]
		}
	}
	return fallback
}

func localeLanguage() string {
	if locale := os.Getenv("LC_ALL"); locale != "" {
		return locale
	}
	return os.Getenv("LANG")
}

func flagWasSet(flags *flag.FlagSet, name string) bool {
	wasSet := false
	flags.Visit(func(item *flag.Flag) {
		if item.Name == name {
			wasSet = true
		}
	})
	return wasSet
}

func commandHelp(args []string, commands ...string) (string, bool) {
	for index := 0; index+1 < len(args); index++ {
		next := args[index+1]
		if next != "--help" && next != "-h" && next != "help" {
			continue
		}
		for _, command := range commands {
			if args[index] == "--"+command {
				return command, true
			}
		}
	}
	return "", false
}

func normalizeOptionalBoolFlag(args []string, name string) []string {
	normalized := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg != name {
			normalized = append(normalized, arg)
			continue
		}
		value := "true"
		if index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
			index++
			value = args[index]
		}
		normalized = append(normalized, name+"="+value)
	}
	return normalized
}
