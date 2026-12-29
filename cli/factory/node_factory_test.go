package factory

import (
	"testing"

	"github.com/NethermindEth/sedge/internal/pkg/clients"
)

type fakeArbFlags struct {
	executionApiUrl string
	l2ExecutionName string
}

func (f *fakeArbFlags) GetExecutionName() string            { return "" }
func (f *fakeArbFlags) GetConsensusName() string            { return "" }
func (f *fakeArbFlags) GetValidatorName() string            { return "" }
func (f *fakeArbFlags) GetOptimismName() string             { return "" }
func (f *fakeArbFlags) GetTaikoName() string                { return "" }
func (f *fakeArbFlags) GetSurgeName() string                { return "" }
func (f *fakeArbFlags) GetArbitrumName() string             { return "" }
func (f *fakeArbFlags) GetL2ExecutionName() string          { return f.l2ExecutionName }
func (f *fakeArbFlags) GetDistributedValidatorName() string { return "" }
func (f *fakeArbFlags) GetExecutionApiUrl() string          { return f.executionApiUrl }
func (f *fakeArbFlags) GetNetwork() string                  { return "" }
func (f *fakeArbFlags) IsNoValidator() bool                 { return false }

func TestNewArbitrumNodeInitializer(t *testing.T) {
	init := NewArbitrumNodeInitializer()
	if init == nil {
		t.Fatal("nil initializer")
	}
	if init.serviceType != "arbitrum" {
		t.Errorf("serviceType: want arbitrum, got %q", init.serviceType)
	}
	if init.l2ExecutionType != "arbexecution" {
		t.Errorf("l2ExecutionType: want arbexecution, got %q", init.l2ExecutionType)
	}
	if init.config.clientType != "arbitrum" {
		t.Errorf("config.clientType: want arbitrum, got %q", init.config.clientType)
	}
	if init.config.forceName != "nitro" {
		t.Errorf("config.forceName: want nitro, got %q", init.config.forceName)
	}
}

func TestArbitrumNodeInitializer_Initialize_NoStripHyphen(t *testing.T) {
	allClients := clients.OrderedClients{
		"arbitrum":     {"nitro": &clients.Client{Name: "nitro", Type: "arbitrum", Supported: true}},
		"arbexecution": {"nethermind-arbitrum": &clients.Client{Name: "nethermind-arbitrum", Type: "arbexecution", Supported: true}},
	}
	init := NewArbitrumNodeInitializer()
	rollup, err := init.Initialize(allClients, &fakeArbFlags{})
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if rollup == nil || rollup.Name != "nitro" {
		t.Errorf("rollup: want Name=nitro, got %+v", rollup)
	}
	if init.execClient == nil || init.execClient.Name != "nethermind-arbitrum" {
		t.Errorf("EL: want Name=nethermind-arbitrum, got %+v", init.execClient)
	}
}

func l2Clients(clientType string, names ...string) clients.ClientMap {
	m := clients.ClientMap{}
	for _, name := range names {
		m[name] = &clients.Client{Name: name, Type: clientType, Supported: true}
	}
	return m
}

func TestL2ExecutionNames(t *testing.T) {
	tests := []struct {
		flag, wantName, wantImage string
		taiko                     bool
	}{
		{flag: "op-reth", wantName: "opreth"},
		{flag: "opreth", wantName: "opreth"},
		{flag: "op-geth", wantName: "opgeth"},
		{flag: "op-nethermind:my-registry.io:5000/op-nm:1.0", wantName: "opnethermind", wantImage: "my-registry.io:5000/op-nm:1.0"},
		{flag: "taiko-geth", wantName: "taikogeth", taiko: true},
		{flag: "alethia-reth", wantName: "alethiareth", taiko: true},
		{flag: "alethia-reth:custom-image:v1", wantName: "alethiareth", wantImage: "custom-image:v1", taiko: true},
	}
	for _, tt := range tests {
		t.Run(tt.flag, func(t *testing.T) {
			allClients := clients.OrderedClients{
				"optimism":    l2Clients("optimism", "opnode"),
				"opexecution": l2Clients("opexecution", "opgeth", "opnethermind", "opreth"),
				"taiko":       l2Clients("taiko", "taikoclient"),
				"texecution":  l2Clients("texecution", "taikogeth", "taikonethermind", "alethiareth"),
			}
			flags := &fakeArbFlags{l2ExecutionName: tt.flag}
			var got *clients.Client
			if tt.taiko {
				init := NewTaikoNodeInitializer()
				if _, err := init.Initialize(allClients, flags); err != nil {
					t.Fatal(err)
				}
				got = init.execClient
			} else {
				init := NewOptimismNodeInitializer()
				if _, err := init.Initialize(allClients, flags); err != nil {
					t.Fatal(err)
				}
				got = init.execClient
			}
			if got.Name != tt.wantName {
				t.Errorf("name: want %q, got %q", tt.wantName, got.Name)
			}
			if got.Modified != (tt.wantImage != "") {
				t.Errorf("modified: got %v", got.Modified)
			}
			if tt.wantImage != "" && got.Image != tt.wantImage {
				t.Errorf("image: want %q, got %q", tt.wantImage, got.Image)
			}
			if got.Image == "" {
				t.Error("image is empty")
			}
		})
	}
}

func TestRandomL2Execution(t *testing.T) {
	// Only op-geth supported: nothing left to choose
	init := NewOptimismNodeInitializer()
	if _, err := init.Initialize(clients.OrderedClients{
		"optimism":    l2Clients("optimism", "opnode"),
		"opexecution": l2Clients("opexecution", "opgeth"),
	}, &fakeArbFlags{}); err == nil {
		t.Errorf("op-geth was chosen randomly: %+v", init.execClient)
	}

	taikoInit := NewTaikoNodeInitializer()
	if _, err := taikoInit.Initialize(clients.OrderedClients{
		"taiko":      l2Clients("taiko", "taikoclient"),
		"texecution": l2Clients("texecution", "taikogeth"),
	}, &fakeArbFlags{}); err != nil {
		t.Fatal(err)
	}
	if taikoInit.execClient.Name != "taikogeth" {
		t.Errorf("want taikogeth, got %q", taikoInit.execClient.Name)
	}
}

func TestArbitrumUpdateResult_ExternalL1(t *testing.T) {
	// Without external-L1: Execution/Consensus stay intact.
	exec := &clients.Client{Name: "geth"}
	cons := &clients.Client{Name: "lighthouse"}
	rollup := &clients.Client{Name: "nitro"}
	execL2 := &clients.Client{Name: "nethermind-arbitrum"}

	init := NewArbitrumNodeInitializer()
	init.execClient = execL2
	init.flags = &fakeArbFlags{} // executionApiUrl == ""

	result := &clients.Clients{Execution: exec, Consensus: cons}
	init.UpdateResult(result, rollup)
	if result.Execution != exec || result.Consensus != cons {
		t.Errorf("non-external mode: should not have cleared L1 clients")
	}
	if result.Arbitrum != rollup || result.L2Execution != execL2 {
		t.Errorf("non-external mode: rollup/EL not set")
	}

	// With external-L1: Execution/Consensus get cleared.
	init.flags = &fakeArbFlags{executionApiUrl: "http://l1:8545"}
	result = &clients.Clients{Execution: exec, Consensus: cons}
	init.UpdateResult(result, rollup)
	if result.Execution != nil || result.Consensus != nil {
		t.Errorf("external mode: should have cleared L1 clients, got Execution=%v Consensus=%v", result.Execution, result.Consensus)
	}
}
