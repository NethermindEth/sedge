/*
Copyright 2022 Nethermind

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
package generate

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/NethermindEth/sedge/internal/pkg/env"

	"github.com/NethermindEth/sedge/configs"
	"github.com/NethermindEth/sedge/internal/pkg/clients"
	"github.com/NethermindEth/sedge/internal/utils"
	"github.com/NethermindEth/sedge/templates"
	log "github.com/sirupsen/logrus"
)

const (
	execution      = "execution"
	consensus      = "consensus"
	validator      = "validator"
	optimism       = "optimism"
	opExecution    = "opexecution"
	taiko          = "taiko"
	taikoExecution = "texecution"
	surge          = "surge"
	surgeExecution = "sexecution"
	arbitrum       = "arbitrum"
	arbExecution   = "arbexecution"

	validatorImport      = "validator-import"
	mevBoost             = "mev-boost"
	configConsensus      = "config_consensus"
	empty                = "empty"
	distributedValidator = "distributedValidator"
	charon               = "charon"
)

// validateClients validates each client in GenData
func validateClients(gd *GenData) error {
	c := clients.ClientInfo{Network: gd.Network}
	if err := validateConsensus(gd, &c); err != nil {
		return err
	}
	if err := validateExecution(gd, &c); err != nil {
		return err
	}
	if err := validateValidator(gd, &c); err != nil {
		return err
	}
	if err := validateDistributedValidator(gd, &c); err != nil {
		return err
	}
	return nil
}

// validateValidator validates the validator client in GenData
func validateValidator(gd *GenData, c *clients.ClientInfo) error {
	if gd.ValidatorClient == nil {
		return nil
	}
	validatorClients, err := c.SupportedClients(validator)
	if err != nil {
		return ErrUnableToGetClientsInfo
	}
	if !utils.Contains(validatorClients, gd.ValidatorClient.Name) {
		return ErrValidatorClientNotValid
	}
	return nil
}

// validateDistributedValidator validates the validator client in GenData
func validateDistributedValidator(gd *GenData, c *clients.ClientInfo) error {
	if gd.DistributedValidatorClient == nil {
		return nil
	}
	distributedValidatorClients, err := c.SupportedClients(distributedValidator)
	if err != nil {
		return ErrUnableToGetClientsInfo
	}
	if !utils.Contains(distributedValidatorClients, gd.DistributedValidatorClient.Name) {
		return ErrDistributedValidatorClientNotValid
	}
	return nil
}

// validateExecution validates the execution client in GenData
func validateExecution(gd *GenData, c *clients.ClientInfo) error {
	if gd.ExecutionClient == nil {
		return nil
	}
	executionClients, err := c.SupportedClients(execution)
	if err != nil {
		return ErrUnableToGetClientsInfo
	}
	if !utils.Contains(executionClients, gd.ExecutionClient.Name) {
		return ErrExecutionClientNotValid
	}
	return nil
}

// validateConsensus validates the consensus client in GenData
func validateConsensus(gd *GenData, c *clients.ClientInfo) error {
	if gd.ConsensusClient == nil {
		return nil
	}

	consensusClients, err := c.SupportedClients(consensus)
	if err != nil {
		return ErrUnableToGetClientsInfo
	}
	if !utils.Contains(consensusClients, gd.ConsensusClient.Name) {
		return ErrConsensusClientNotValid
	}
	return nil
}

type arbResolved struct {
	chainID              uint64
	chainspec            string
	effectiveSnapshotURL string
	initMode             string // "snapshot" | "empty"
}

// resolveArbitrum looks up the configured arbitrum chain and merges its defaults
// with any user-provided overrides. Returns nil when arbitrum is not in play.
func resolveArbitrum(gd *GenData) (*arbResolved, error) {
	if gd.ArbChain == "" {
		return nil, nil
	}
	cfg, err := configs.ArbitrumChain(gd.ArbChain)
	if err != nil {
		return nil, err
	}
	snap := gd.ArbSnapshotURL
	if snap == "" {
		snap = cfg.DefaultSnapshotURL
	}
	mode := "empty"
	if snap != "" {
		mode = "snapshot"
	}
	return &arbResolved{
		chainID:              cfg.ChainID,
		chainspec:            cfg.NethermindChainspec,
		effectiveSnapshotURL: snap,
		initMode:             mode,
	}, nil
}

// mapClients convert genData clients to clients.Clients
func mapClients(gd *GenData) map[string]*clients.Client {
	var l2OpClient, l2TaikoClient, l2SurgeClient, l2ArbClient *clients.Client

	if gd.OptimismClient != nil {
		l2OpClient = gd.L2ExecutionClient
	}
	if gd.TaikoClient != nil {
		l2TaikoClient = gd.L2ExecutionClient
	}
	if gd.SurgeClient != nil {
		l2SurgeClient = gd.L2ExecutionClient
	}
	if gd.ArbitrumClient != nil {
		l2ArbClient = gd.L2ExecutionClient
	}

	cls := map[string]*clients.Client{
		execution:            gd.ExecutionClient,
		consensus:            gd.ConsensusClient,
		validator:            gd.ValidatorClient,
		optimism:             gd.OptimismClient,
		opExecution:          l2OpClient,
		taiko:                gd.TaikoClient,
		taikoExecution:       l2TaikoClient,
		surge:                gd.SurgeClient,
		surgeExecution:       l2SurgeClient,
		arbitrum:             gd.ArbitrumClient,
		arbExecution:         l2ArbClient,
		distributedValidator: gd.DistributedValidatorClient,
	}

	return cls
}

// ComposeFile generates a docker-compose file with the provided GenData
func ComposeFile(gd *GenData, at io.Writer) error {
	// Check empty data
	if gd == nil {
		return ErrEmptyData
	}
	err := validateClients(gd)
	if err != nil {
		return err
	}
	// Check for port occupation
	defaultsPorts := map[string]uint16{
		"ELDiscovery":       configs.DefaultDiscoveryPortEL,
		"ELMetrics":         configs.DefaultMetricsPortEL,
		"ELApi":             configs.DefaultApiPortEL,
		"ELAuth":            configs.DefaultAuthPortEL,
		"ELWS":              configs.DefaultWSPortEL,
		"CLDiscovery":       configs.DefaultDiscoveryPortCL,
		"CLQuic":            configs.DefaultQuicPortCL,
		"CLMetrics":         configs.DefaultMetricsPortCL,
		"CLApi":             configs.DefaultApiPortCL,
		"CLAdditionalApi":   configs.DefaultAdditionalApiPortCL,
		"VLMetrics":         configs.DefaultMetricsPortVL,
		"MevPort":           configs.DefaultMevPort,
		"ApiPortELL2":       configs.DefaultApiPortELL2,
		"AuthPortELL2":      configs.DefaultAuthPortELL2,
		"DiscoveryPortELL2": configs.DefaultDiscoveryPortELL2,
		"MetricsPortELL2":   configs.DefaultMetricsPortELL2,
		"DVDiscovery":       configs.DefaultDiscoveryPortDV,
		"DVMetrics":         configs.DefaultMetricsPortDV,
		"DVApi":             configs.DefaultApiPortDV,
	}
	ports, err := utils.AssignPorts("localhost", defaultsPorts)
	if err != nil {
		// notest
		return fmt.Errorf(configs.PortOccupationError, err)
	}
	gd.Ports = ports

	rawBaseTmp, err := templates.Services.ReadFile(strings.Join([]string{"services", "docker-compose_base.tmpl"}, "/"))
	if err != nil {
		return err
	}

	baseTmp, err := template.New("docker-compose").Parse(string(rawBaseTmp))
	if err != nil {
		return err
	}

	cls := mapClients(gd)
	networkConfig := configs.NetworksConfigs()[gd.Network]
	for tmpKind, client := range cls {
		var name string
		if client == nil {
			name = empty
		} else {
			name = client.Name
		}
		tmp, err := templates.Services.ReadFile(strings.Join([]string{
			"services",
			networkConfig.NetworkService,
			tmpKind,
			name + ".tmpl",
		}, "/"))
		if err != nil {
			return err
		}
		_, err = baseTmp.Parse(string(tmp))
		if err != nil {
			return err
		}
	}
	validatorBlockerTemplate := "validator-blocker"

	// Parse validator-blocker template
	tmp, err := templates.Services.ReadFile(strings.Join([]string{"services", validatorBlockerTemplate + ".tmpl"}, "/"))
	if err != nil {
		return err
	}
	if _, err = baseTmp.Parse(string(tmp)); err != nil {
		return err
	}

	// Check for splitted network flags
	splittedNetwork, err := env.CheckVariableBase(env.ReSPLITTED, gd.Network)
	if err != nil {
		return err
	}

	// Check vars related to Consensus service
	var xeeVersion, clCheckpointSyncUrl bool

	if cls[execution] != nil {
		gd.ExecutionClient.Endpoint = configs.OnPremiseExecutionURL
	}

	if cls[consensus] != nil {
		gd.ConsensusClient.Endpoint = configs.OnPremiseConsensusURL
		// Check for XEE_VERSION in teku
		xeeVersion, err = env.CheckVariable(env.ReXEEV, gd.Network, "consensus", gd.ConsensusClient.Name)
		if err != nil {
			return err
		}

		clCheckpointSyncUrl, err = env.CheckVariable(env.ReCHECKPOINT, gd.Network, "consensus", gd.ConsensusClient.Name)
		if err != nil {
			return err
		}
	}

	// Check for CL Bootnode nodes
	if len(gd.CCBootnodes) == 0 {
		gd.CCBootnodes = configs.NetworksConfigs()[gd.Network].DefaultCCBootnodes
	}

	// Check for EL Bootnode nodes
	if len(gd.ECBootnodes) == 0 {
		gd.ECBootnodes = configs.NetworksConfigs()[gd.Network].DefaultECBootnodes
	}
	var mevSupported bool
	if cls[validator] != nil {
		mevSupported, err = env.CheckVariable(env.ReMEV, gd.Network, "validator", gd.ValidatorClient.Name)
		if err != nil {
			return err
		}
	}
	// If consensus is running with the validator, and the MevBoostEndpoint is not set, set it to the default value
	if cls[consensus] != nil && cls[validator] != nil && gd.MevBoostEndpoint == "" && gd.Mev {
		mevSupported, err = env.CheckVariable(env.ReMEV, gd.Network, "validator", gd.ConsensusClient.Name)
		if err != nil {
			return err
		}
		if mevSupported {
			gd.MevBoostEndpoint = fmt.Sprintf("%s:%v", configs.DefaultMevBoostEndpoint, gd.Ports["MevPort"])
		}
	}
	gd.MevBoostService = slices.Contains(gd.Services, "mev-boost")

	if gd.Distributed {
		// Check for distributed validator
		if cls[distributedValidator] != nil {
			gd.DistributedValidatorClient.Endpoint = configs.OnPremiseDistributedValidatorURL
		}
	}
	consensusApiUrl := gd.ConsensusApiUrl
	if cls[consensus] != nil && consensusApiUrl == "" {
		consensusApiUrl = fmt.Sprintf("%s:%v", endpointOrEmpty(cls[consensus]), gd.Ports["CLApi"])
	}

	arb, err := resolveArbitrum(gd)
	if err != nil {
		return err
	}
	var arbChainID uint64
	arbInitMode := ""
	if arb != nil && gd.ArbitrumClient != nil {
		arbChainID = arb.chainID
		arbInitMode = arb.initMode
	}

	// op-node defaults to "reth", which op-reth and Nethermind work with
	opEngineKind := ""
	if gd.L2ExecutionClient != nil && gd.L2ExecutionClient.Name == "opgeth" {
		opEngineKind = "geth"
	}

	data := DockerComposeData{
		Services:            gd.Services,
		Network:             gd.Network,
		Distributed:         gd.Distributed,
		XeeVersion:          xeeVersion,
		Mev:                 networkConfig.SupportsMEVBoost && (gd.MevBoostService || (mevSupported && gd.Mev)),
		MevBoostOnValidator: gd.MevBoostService || (mevSupported && gd.Mev) || gd.MevBoostOnValidator,
		MevPort:             gd.Ports["MevPort"],
		MevBoostEndpoint:    gd.MevBoostEndpoint,
		MevImage:            gd.MevImage,
		CheckpointSyncUrl:   gd.CheckpointSyncUrl,
		FeeRecipient:        gd.FeeRecipient,
		ElDiscoveryPort:     gd.Ports["ELDiscovery"],
		ElMetricsPort:       gd.Ports["ELMetrics"],
		ElApiPort:           gd.Ports["ELApi"],
		ElAuthPort:          gd.Ports["ELAuth"],
		ElWsPort:            gd.Ports["ELWS"],
		ClDiscoveryPort:     gd.Ports["CLDiscovery"],
		ClQuicPort:          gd.Ports["CLQuic"],
		ClMetricsPort:       gd.Ports["CLMetrics"],
		ClApiPort:           gd.Ports["CLApi"],
		ClAdditionalApiPort: gd.Ports["CLAdditionalApi"],
		VlMetricsPort:       gd.Ports["VLMetrics"],
		ElL2ApiPort:         gd.Ports["ApiPortELL2"],
		ElL2AuthPort:        gd.Ports["AuthPortELL2"],
		ElL2DiscoveryPort:   gd.Ports["DiscoveryPortELL2"],
		ElL2MetricsPort:     gd.Ports["MetricsPortELL2"],
		FallbackELUrls:      gd.FallbackELUrls,
		ElExtraFlags:        gd.ElExtraFlags,
		ElL2ExtraFlags:      gd.ElL2ExtraFlags,
		OpEngineKind:        opEngineKind,
		OPExtraFlags:        gd.OpExtraFlags,
		NetworkPrefix:       gd.Chain,
		ClExtraFlags:        gd.ClExtraFlags,
		VlExtraFlags:        gd.VlExtraFlags,
		DvExtraFlags:        gd.DvExtraFlags,
		ECBootnodes:         strings.Join(gd.ECBootnodes, ","),
		CCBootnodes:         strings.Join(gd.CCBootnodes, ","),
		CCBootnodesList:     gd.CCBootnodes,
		MapAllPorts:         gd.MapAllPorts,
		SplittedNetwork:     splittedNetwork,
		ClCheckpointSyncUrl: clCheckpointSyncUrl,
		LoggingDriver:       gd.LoggingDriver,
		VLStartGracePeriod:  gd.VLStartGracePeriod,
		CustomNetwork:       gd.Network == configs.NetworkCustom, // Used custom templates
		CustomConsensusConfigs: gd.CustomNetworkConfigPath != "" ||
			gd.CustomGenesisPath != "" ||
			gd.CustomDeployBlockPath != "", // Have custom configs paths
		CustomChainSpecPath:     gd.CustomChainSpecPath,     // Path to chainspec.json
		CustomNetworkConfigPath: gd.CustomNetworkConfigPath, // Path to config.yaml
		CustomGenesisPath:       gd.CustomGenesisPath,       // Path to genesis.ssz
		CustomDeployBlockPath:   gd.CustomDeployBlockPath,   // Path to deploy_block.txt
		UID:                     os.Geteuid(),
		GID:                     os.Getegid(),
		ContainerTag:            gd.ContainerTag,
		ConsensusApiURL:         consensusApiUrl,
		DVDiscoveryPort:         gd.Ports["DVDiscovery"],
		DVMetricsPort:           gd.Ports["DVMetrics"],
		DVApiPort:               gd.Ports["DVApi"],
		ArbExtraFlags:           gd.ArbExtraFlags,
		ArbChainID:              arbChainID,
		ArbInitMode:             arbInitMode,
	}

	// Save to writer
	err = baseTmp.Execute(at, data)
	if err != nil {
		return err
	}

	return nil
}

// EnvFile generates a .env file with the provided GenData
func EnvFile(gd *GenData, at io.Writer) error {
	rawBaseTmp, err := templates.Envs.ReadFile(strings.Join([]string{"envs", gd.Network, "env_base.tmpl"}, "/"))
	if err != nil {
		return ErrTemplateNotFound
	}

	baseTmp, err := template.New("env").Parse(string(rawBaseTmp))
	if err != nil {
		return err
	}

	cls := mapClients(gd)
	networkConfig := configs.NetworksConfigs()[gd.Network]
	for tmpKind, client := range cls {
		var tmp []byte
		if client == nil {
			tmp, err = templates.Services.ReadFile(strings.Join([]string{
				"services",
				networkConfig.NetworkService,
				tmpKind,
				"empty.tmpl",
			}, "/"))
			if err != nil {
				return err
			}
		} else {
			tmp, err = templates.Envs.ReadFile(strings.Join([]string{"envs", gd.Network, tmpKind, client.Name + ".tmpl"}, "/"))
			if err != nil {
				return err
			}
		}
		_, err = baseTmp.Parse(string(tmp))
		if err != nil {
			return err
		}
	}
	executionApiUrl := gd.ExecutionApiUrl
	executionAuthUrl := gd.ExecutionAuthUrl
	if cls[execution] != nil {
		if executionApiUrl == "" {
			executionApiUrl = fmt.Sprintf("%s:%v", cls[execution].Endpoint, gd.Ports["ELApi"])
		}
		if executionAuthUrl == "" {
			executionAuthUrl = fmt.Sprintf("%s:%v", cls[execution].Endpoint, gd.Ports["ELAuth"])
		}
	}
	consensusApiUrl := gd.ConsensusApiUrl
	consensusAdditionalApiUrl := consensusApiUrl
	if cls[consensus] != nil && consensusApiUrl == "" {
		consensusAdditionalApiUrl = fmt.Sprintf("%s:%v", endpointOrEmpty(cls[consensus]), gd.Ports["CLAdditionalApi"])
		consensusApiUrl = fmt.Sprintf("%s:%v", endpointOrEmpty(cls[consensus]), gd.Ports["CLApi"])

		// Prysm urls must be without http:// or https://
		if cls[validator] != nil && cls[validator].Name == "prysm" {
			consensusAdditionalApiUrl = fmt.Sprintf("%s:%v", "consensus", gd.Ports["CLAdditionalApi"])
		}
	} else {
		if cls[consensus] != nil && cls[consensus].Name == "prysm" {
			consensusAdditionalApiUrl = fmt.Sprintf("%s:%v", "consensus", gd.Ports["CLAdditionalApi"])
		} else if cls[validator] != nil && cls[validator].Name == "prysm" {
			// Strip the http:// or https:// from the url
			consensusAdditionalApiUrl = strings.TrimPrefix(consensusAdditionalApiUrl, "http://")
			consensusAdditionalApiUrl = strings.TrimPrefix(consensusAdditionalApiUrl, "https://")
		} else {
			consensusAdditionalApiUrl = consensusApiUrl
		}
	}

	if cls[optimism] != nil || cls[taiko] != nil || cls[surge] != nil || cls[arbitrum] != nil {
		gd.L2ExecutionClient.Endpoint = configs.OnPremiseOpExecutionURL
	}

	executionOPApiUrl := ""
	if cls[optimism] != nil || cls[taiko] != nil || cls[surge] != nil || cls[arbitrum] != nil {
		executionOPApiUrl = fmt.Sprintf("%s:%v", endpointOrEmpty(gd.L2ExecutionClient), gd.Ports["ApiPortELL2"])
	}
	var mevSupported bool
	if cls[validator] != nil {
		mevSupported, err = env.CheckVariable(env.ReMEV, gd.Network, "validator", gd.ValidatorClient.Name)
		if err != nil {
			return err
		}
	}
	// If consensus is running with the validator, and the MevBoostEndpoint is not set, set it to the default value
	if cls[consensus] != nil && cls[validator] != nil && gd.MevBoostEndpoint == "" && gd.Mev {
		mevSupported, err = env.CheckVariable(env.ReMEV, gd.Network, "validator", gd.ConsensusClient.Name)
		if err != nil {
			return err
		}
		if mevSupported {
			gd.MevBoostEndpoint = fmt.Sprintf("%s:%v", configs.DefaultMevBoostEndpoint, gd.Ports["MevPort"])
		}
	}

	graffiti := gd.Graffiti
	if graffiti == "" {
		graffiti = generateGraffiti(gd.ExecutionClient, gd.ConsensusClient, gd.ValidatorClient)
	}

	if len(gd.RelayURLs) == 0 {
		gd.RelayURLs = configs.NetworksConfigs()[gd.Network].RelayURLs
	}

	if gd.CheckpointSyncUrl == "" {
		gd.CheckpointSyncUrl = configs.NetworksConfigs()[gd.Network].CheckpointSyncURL
	}
	elL2Image := ""
	if gd.L2ExecutionClient != nil {
		elL2Image = imageOrEmpty(gd.L2ExecutionClient, gd.LatestVersion)
	}
	opImageVersion := ""
	rethNetwork := ""
	if gd.OptimismClient != nil {
		opImageVersion = imageOrEmpty(cls[optimism], gd.LatestVersion)
		if gd.Network == configs.NetworkMainnet {
			if gd.Chain == "op" {
				rethNetwork = "optimism"
			} else {
				rethNetwork = gd.Chain
			}
		}
		if gd.Network == configs.NetworkSepolia {
			if gd.Chain == "op" {
				rethNetwork = "optimism-sepolia"
			} else {
				rethNetwork = gd.Chain + "-sepolia"
			}
		}
	}

	taikoImage := ""
	if gd.TaikoClient != nil {
		taikoImage = imageOrEmpty(cls[taiko], gd.LatestVersion)
	}
	surgeImage := ""
	if gd.SurgeClient != nil {
		surgeImage = imageOrEmpty(cls[surge], gd.LatestVersion)
	}

	arbImage := ""
	if gd.ArbitrumClient != nil {
		arbImage = imageOrEmpty(cls[arbitrum], gd.LatestVersion)
	}

	arbCfg, err := resolveArbitrum(gd)
	if err != nil {
		return err
	}
	var arbChainspec string
	arbSnapshotURL := gd.ArbSnapshotURL
	if arbCfg != nil {
		arbChainspec = arbCfg.chainspec
		arbSnapshotURL = arbCfg.effectiveSnapshotURL
	}
	parentChainRPCURL := gd.ParentChainRPCURL
	if parentChainRPCURL == "" {
		parentChainRPCURL = executionApiUrl
	}
	parentChainBeacon := gd.ParentChainBeacon
	if parentChainBeacon == "" {
		parentChainBeacon = consensusApiUrl
	}

	executionWSApiURL := ""
	if len(executionApiUrl) > 0 {
		// If the execution API URL is set, then we need to change https: for ws: at the beginning
		if strings.HasPrefix(executionApiUrl, "https:") {
			executionWSApiURL = strings.Replace(executionApiUrl, "https:", "ws:", 1)
		} else if strings.HasPrefix(executionApiUrl, "http:") {
			executionWSApiURL = strings.Replace(executionApiUrl, "http:", "ws:", 1)
		} else {
			executionWSApiURL = executionApiUrl
		}
	}
	distributedValidatorApiUrl := ""
	if gd.Distributed {
		// Check for distributed validator
		if cls[distributedValidator] != nil {
			distributedValidatorApiUrl = fmt.Sprintf("%s:%v", cls[distributedValidator].Endpoint, gd.Ports["DVApi"])
		}
	}

	data := EnvData{
		Services:                   gd.Services,
		Mev:                        networkConfig.SupportsMEVBoost && (gd.MevBoostService || (mevSupported && gd.Mev) || gd.MevBoostOnValidator),
		ElImage:                    imageOrEmpty(cls[execution], gd.LatestVersion),
		ElL2Image:                  elL2Image,
		TaikoImageVersion:          taikoImage,
		SurgeImageVersion:          surgeImage,
		ElDataDir:                  "./" + configs.ExecutionDir,
		CcImage:                    networkImage(gd.Network, cls[consensus], gd.LatestVersion),
		CcDataDir:                  "./" + configs.ConsensusDir,
		VlImage:                    networkImage(gd.Network, cls[validator], gd.LatestVersion),
		VlDataDir:                  "./" + configs.ValidatorDir,
		ExecutionApiURL:            executionApiUrl,
		ExecutionAuthURL:           executionAuthUrl,
		ConsensusApiURL:            consensusApiUrl,
		ConsensusAdditionalApiURL:  consensusAdditionalApiUrl,
		FeeRecipient:               gd.FeeRecipient,
		JWTSecretPath:              gd.JWTSecretPath,
		ExecutionEngineName:        nameOrEmpty(cls[execution]),
		ConsensusClientName:        nameOrEmpty(cls[consensus]),
		KeystoreDir:                "./" + configs.KeystoreDir,
		Graffiti:                   graffiti,
		RelayURLs:                  strings.Join(gd.RelayURLs, ","),
		CheckpointSyncUrl:          gd.CheckpointSyncUrl,
		ExecutionL2ApiURL:          executionOPApiUrl,
		JWTL2SecretPath:            gd.JWTSecretL2,
		ElL2ApiPort:                gd.Ports["ApiPortELL2"],
		ElL2AuthPort:               gd.Ports["AuthPortELL2"],
		ExecutionWSApiURL:          executionWSApiURL,
		Distributed:                gd.Distributed,
		DistributedValidatorApiUrl: distributedValidatorApiUrl,
		DvDataDir:                  "./" + configs.DistributedValidatorDir,
		DvImage:                    imageOrEmpty(cls[distributedValidator], gd.LatestVersion),
		OPImageVersion:             opImageVersion,
		OpSequencerHttp:            gd.Sequencer,
		RethNetwork:                rethNetwork,
		ArbImageVersion:            arbImage,
		ArbDataDir:                 "./" + configs.ArbitrumDir,
		ArbChainspec:               arbChainspec,
		ArbSnapshotURL:             arbSnapshotURL,
		ParentChainRPCURL:          parentChainRPCURL,
		ParentChainBeacon:          parentChainBeacon,
	}

	// Save to writer
	err = baseTmp.Execute(at, data)
	if err != nil {
		return err
	}

	return nil
}

type CustomConfigsSources struct {
	ChainSpecSrc     string
	NetworkConfigSrc string
	GenesisSrc       string
	DeployBlockSrc   string
}

type CustomNetworkConfigsData struct {
	ChainSpecPath     string
	NetworkConfigPath string
	GenesisPath       string
	DeployBlockPath   string
}

func CustomNetworkConfigs(generationPath, network string, sources CustomConfigsSources) (CustomNetworkConfigsData, error) {
	var customNetworkConfigsData CustomNetworkConfigsData
	networkData, ok := configs.NetworksConfigs()[network]
	if !ok {
		return customNetworkConfigsData, fmt.Errorf(configs.UnknownNetworkError, network)
	}
	valueOrDefault := func(value, def string) string {
		if value != "" {
			return value
		}
		return def
	}
	chainSpecSrc := valueOrDefault(sources.ChainSpecSrc, networkData.DefaultCustomChainSpecSrc)
	networkConfigSrc := valueOrDefault(sources.NetworkConfigSrc, networkData.DefaultCustomConfigSrc)
	genesisSrc := valueOrDefault(sources.GenesisSrc, networkData.DefaultCustomGenesisSrc)
	deployBlock := valueOrDefault(sources.DeployBlockSrc, networkData.DefaultCustomDeployBlock)

	// Check if any custom config is needed
	if chainSpecSrc == "" && networkConfigSrc == "" && genesisSrc == "" && deployBlock == "" {
		return customNetworkConfigsData, nil
	}

	// Setup destination folder
	destFolder := filepath.Join(generationPath, configs.CustomNetworkConfigsFolder)
	if _, err := os.Stat(destFolder); err != nil {
		if os.IsNotExist(err) {
			err = os.Mkdir(destFolder, os.ModePerm)
			if err != nil {
				return customNetworkConfigsData, err
			}
		} else {
			return customNetworkConfigsData, err
		}
	}

	if chainSpecSrc != "" {
		customNetworkConfigsData.ChainSpecPath = filepath.Join(destFolder, configs.ExecutionNetworkConfigFileName)
		log.Info(configs.GettingCustomChainSpec)
		err := utils.DownloadOrCopy(chainSpecSrc, customNetworkConfigsData.ChainSpecPath, true)
		if err != nil {
			return customNetworkConfigsData, err
		}
		customNetworkConfigsData.ChainSpecPath, err = filepath.Abs(customNetworkConfigsData.ChainSpecPath)
		if err != nil {
			return customNetworkConfigsData, err
		}
	}

	if networkConfigSrc != "" {
		customNetworkConfigsData.NetworkConfigPath = filepath.Join(destFolder, configs.ConsensusNetworkConfigFileName)
		log.Info(configs.GettingCustomNetworkConfig)
		err := utils.DownloadOrCopy(networkConfigSrc, customNetworkConfigsData.NetworkConfigPath, true)
		if err != nil {
			return customNetworkConfigsData, err
		}
		customNetworkConfigsData.NetworkConfigPath, err = filepath.Abs(customNetworkConfigsData.NetworkConfigPath)
		if err != nil {
			return customNetworkConfigsData, err
		}
	}

	if genesisSrc != "" {
		customNetworkConfigsData.GenesisPath = filepath.Join(destFolder, configs.ConsensusNetworkGenesisFileName)
		log.Info(configs.GettingCustomGenesis)
		err := utils.DownloadOrCopy(genesisSrc, customNetworkConfigsData.GenesisPath, true)
		if err != nil {
			return customNetworkConfigsData, err
		}
		customNetworkConfigsData.GenesisPath, err = filepath.Abs(customNetworkConfigsData.GenesisPath)
		if err != nil {
			return customNetworkConfigsData, err
		}
	}

	if deployBlock != "" {
		customNetworkConfigsData.DeployBlockPath = filepath.Join(destFolder, configs.ConsensusNetworkDeployBlockFileName)
		log.Info(configs.WritingCustomDeployBlock)
		err := os.WriteFile(customNetworkConfigsData.DeployBlockPath, []byte(deployBlock), os.ModePerm)
		if err != nil {
			return customNetworkConfigsData, fmt.Errorf(configs.ErrorWritingDeployBlockFile, customNetworkConfigsData.DeployBlockPath, err)
		}
		customNetworkConfigsData.DeployBlockPath, err = filepath.Abs(customNetworkConfigsData.DeployBlockPath)
		if err != nil {
			return customNetworkConfigsData, err
		}
	}

	return customNetworkConfigsData, nil
}

// endpointOrEmpty returns the endpoint of the client if it is not nil, otherwise returns an empty string
func endpointOrEmpty(cls *clients.Client) string {
	if cls != nil {
		return cls.Endpoint
	}
	return ""
}

// nameOrEmpty returns the name of the client if it is not nil, otherwise returns an empty string
func nameOrEmpty(cls *clients.Client) string {
	if cls != nil {
		return cls.Name
	}
	return ""
}

// generateGraffiti generates a graffiti string based on the execution, consensus and validator clients
func generateGraffiti(execution, consensus, validator *clients.Client) string {
	if consensus != nil && execution != nil {
		if validator != nil {
			if consensus.Name == validator.Name {
				return strings.Join([]string{nameOrEmpty(execution), nameOrEmpty(consensus)}, "-")
			}
		}
	}
	return joinIfNotEmpty(nameOrEmpty(execution), nameOrEmpty(consensus), nameOrEmpty(validator))
}

// joinIfNotEmpty joins the strings if they are not empty
func joinIfNotEmpty(strs ...string) string {
	var result []string
	for _, str := range strs {
		if str != "" {
			result = append(result, str)
		}
	}
	return strings.Join(result, "-")
}

// latestTag returns the tag --latest resolves to for the client. It returns false when the
// client's registry has no usable rolling tag, so the pinned image must be kept.
func latestTag(cls *clients.Client) (string, bool) {
	switch cls.Type {
	case "taiko", "surge":
		return "", false
	}
	switch cls.Name {
	case "nimbus":
		return "multiarch-latest", true
	case "prysm":
		// prysm's "latest" tag is stuck on v5.3.2, "stable" follows the releases
		return "stable", true
	case "opnode", "opreth", "nitro":
		// op-node's "latest" tag is stuck on v1.16.6, op-reth and nitro don't publish one
		return "", false
	}
	return "latest", true
}

// networkImage returns the image of the client for the network, which differs from the default one
// when the stable release doesn't work there. Custom images are kept.
func networkImage(network string, cls *clients.Client, latest bool) string {
	if network == configs.NetworkHoodi && cls != nil && cls.Name == "lighthouse" && !cls.Modified {
		// Stable releases have the Gloas fork, active on hoodi, disabled. Remove it when v8.4.0 is released.
		return "sigp/lighthouse:v8.4.0-rc.2"
	}
	return imageOrEmpty(cls, latest)
}

// imageOrEmpty returns the image of the client if it is not nil, otherwise returns an empty string
func imageOrEmpty(cls *clients.Client, latest bool) string {
	if cls == nil {
		return ""
	}
	if latest && !cls.Modified {
		if tag, ok := latestTag(cls); ok {
			return cls.Image[:strings.LastIndex(cls.Image, ":")+1] + tag
		}
	}
	return cls.Image
}
