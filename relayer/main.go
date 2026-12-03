package main

import (
"bufio"
"bytes"
"encoding/base64"
"encoding/json"
"fmt"
"io"
"log"
"math/big"
"net/http"
"os"
"strconv"
"strings"
"time"

"github.com/stellar/go/clients/horizonclient"
"github.com/stellar/go/keypair"
"github.com/stellar/go/network"
"github.com/stellar/go/strkey"
"github.com/stellar/go/txnbuild"
"github.com/stellar/go/xdr"
)

type Config struct {
Network           string `json:"network"`
NetworkPassphrase string `json:"network_passphrase"`
RPCURL            string `json:"rpc_url"`
HorizonURL        string `json:"horizon_url"`
ContractID        string `json:"contract_id"`
XLMSacID          string `json:"xlm_sac_id"`
AdminAddr         string `json:"admin_addr"`
FarmerAddr        string `json:"farmer_addr"`
VendorAddr        string `json:"vendor_addr"`
GaianConfigured   bool   `json:"gaian_configured"`
}

var cfg Config
var httpClient = &http.Client{Timeout: 15 * time.Second}

func loadEnv(path string) {
file, err := os.Open(path)
if err != nil {
log.Printf("Warning: .env not found at %s, using environment variables", path)
return
}
defer file.Close()

scanner := bufio.NewScanner(file)
for scanner.Scan() {
line := strings.TrimSpace(scanner.Text())
if line == "" || strings.HasPrefix(line, "#") {
continue
}
parts := strings.SplitN(line, "=", 2)
if len(parts) == 2 {
os.Setenv(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
}
}
}

func initConfig() {
loadEnv("/mnt/data/hackathon-stellar/.env")
gaianURL := os.Getenv("GAIAN_API_URL")
gaianKey := os.Getenv("GAIAN_API_KEY")

cfg = Config{
Network:           getEnv("NETWORK", "testnet"),
NetworkPassphrase: network.TestNetworkPassphrase,
RPCURL:            getEnv("RPC_URL", "https://soroban-testnet.stellar.org"),
HorizonURL:        getEnv("HORIZON_URL", "https://horizon-testnet.stellar.org"),
ContractID:        getEnv("CONTRACT_ID", "CAKGXK7DJ5MH6BCFHDUTEUB7HQT5DWPKZ2HPTYNIIEMLUD5VNUB6OWKA"),
XLMSacID:          getEnv("XLM_SAC_ID", "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"),
AdminAddr:         getEnv("ADMIN_ADDR", "GCIJFVXR62VE6T32GHUVNERVYDZRXQCN3FBRVCO27HCKATZ45JNOHNDU"),
FarmerAddr:        getEnv("FARMER_ADDR", "GBCTPXXZDVKTUPYFWVH6VLMFYR6KNAZ4OPX3HRDDHYFV67PM7IM7T44I"),
VendorAddr:        getEnv("VENDOR_ADDR", "GABN6OAQ6DOCAJGTIKVJ7NAWAPVRGYTKDXSMFM45CPPOVXQFK4CWVYA4"),
GaianConfigured:   gaianURL != "" && gaianKey != "",
}
}

func getEnv(key, fallback string) string {
if v := os.Getenv(key); v != "" {
return v
}
return fallback
}

// --- Soroban JSON-RPC Helper Structures ---

type rpcRequest struct {
JSONRPC string      `json:"jsonrpc"`
ID      int         `json:"id"`
Method  string      `json:"method"`
Params  interface{} `json:"params,omitempty"`
}

type rpcResponse struct {
JSONRPC string          `json:"jsonrpc"`
ID      int             `json:"id"`
Result  json.RawMessage `json:"result,omitempty"`
Error   *struct {
Code    int    `json:"code"`
Message string `json:"message"`
} `json:"error,omitempty"`
}

func callSorobanRPC(method string, params interface{}) (json.RawMessage, error) {
reqBody, err := json.Marshal(rpcRequest{
JSONRPC: "2.0",
ID:      1,
Method:  method,
Params:  params,
})
if err != nil {
return nil, err
}

resp, err := httpClient.Post(cfg.RPCURL, "application/json", bytes.NewReader(reqBody))
if err != nil {
return nil, fmt.Errorf("RPC_UNAVAILABLE: %v", err)
}
defer resp.Body.Close()

raw, err := io.ReadAll(resp.Body)
if err != nil {
return nil, fmt.Errorf("RPC_UNAVAILABLE: %v", err)
}

var rpcResp rpcResponse
if err := json.Unmarshal(raw, &rpcResp); err != nil {
return nil, fmt.Errorf("RPC_INVALID_RESPONSE: %v", err)
}
if rpcResp.Error != nil {
return nil, fmt.Errorf("RPC_ERROR (%d): %s", rpcResp.Error.Code, rpcResp.Error.Message)
}
return rpcResp.Result, nil
}

// --- ScVal Helpers ---

func makeAddressScVal(addrStr string) (xdr.ScVal, error) {
var scAddr xdr.ScAddress
if strings.HasPrefix(addrStr, "C") {
raw, err := strkey.Decode(strkey.VersionByteContract, addrStr)
if err != nil {
return xdr.ScVal{}, fmt.Errorf("invalid contract address %s: %v", addrStr, err)
}
var cid xdr.ContractId
copy(cid[:], raw)
scAddr = xdr.ScAddress{
	Type:       xdr.ScAddressTypeScAddressTypeContract,
	ContractId: &cid,
}
} else {
raw, err := strkey.Decode(strkey.VersionByteAccountID, addrStr)
if err != nil {
return xdr.ScVal{}, fmt.Errorf("invalid account address %s: %v", addrStr, err)
}
var uint256 xdr.Uint256
copy(uint256[:], raw)
accID := xdr.AccountId{
Type:    xdr.PublicKeyTypePublicKeyTypeEd25519,
Ed25519: &uint256,
}
scAddr = xdr.ScAddress{
Type:      xdr.ScAddressTypeScAddressTypeAccount,
AccountId: &accID,
}
}
return xdr.ScVal{
Type:    xdr.ScValTypeScvAddress,
Address: &scAddr,
}, nil
}

func makeI128ScVal(valStr string) (xdr.ScVal, error) {
bi, ok := new(big.Int).SetString(valStr, 10)
if !ok {
return xdr.ScVal{}, fmt.Errorf("invalid i128 integer: %s", valStr)
}
// Convert signed 128-bit integer to two's complement hi (int64) and lo (uint64)
mask64 := new(big.Int).SetUint64(^uint64(0))
lo := new(big.Int).And(bi, mask64).Uint64()
hiBig := new(big.Int).Rsh(bi, 64)
hi := hiBig.Int64()

parts := xdr.Int128Parts{
Hi: xdr.Int64(hi),
Lo: xdr.Uint64(lo),
}
return xdr.ScVal{
Type: xdr.ScValTypeScvI128,
I128: &parts,
}, nil
}

func scValI128ToString(v xdr.ScVal) string {
if v.Type != xdr.ScValTypeScvI128 || v.I128 == nil {
return "0"
}
hi := new(big.Int).SetInt64(int64(v.I128.Hi))
hi.Lsh(hi, 64)
lo := new(big.Int).SetUint64(uint64(v.I128.Lo))
total := new(big.Int).Add(hi, lo)
return total.String()
}

func buildContractInvokeOp(contractID, fnName string, args []xdr.ScVal) (*txnbuild.InvokeHostFunction, error) {
contractScVal, err := makeAddressScVal(contractID)
if err != nil {
return nil, err
}
return &txnbuild.InvokeHostFunction{
HostFunction: xdr.HostFunction{
Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
InvokeContract: &xdr.InvokeContractArgs{
ContractAddress: *contractScVal.Address,
FunctionName:    xdr.ScSymbol(fnName),
Args:            args,
},
},
}, nil
}

// simulateContractCall builds a dummy envelope for read-only simulation via Soroban RPC
func simulateContractCall(sourceAddr, fnName string, args []xdr.ScVal) (xdr.ScVal, string, error) {
op, err := buildContractInvokeOp(cfg.ContractID, fnName, args)
if err != nil {
return xdr.ScVal{}, "", err
}

srcAcc := txnbuild.NewSimpleAccount(sourceAddr, 0)
tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
SourceAccount:        &srcAcc,
IncrementSequenceNum: false,
Operations:           []txnbuild.Operation{op},
BaseFee:              txnbuild.MinBaseFee,
Preconditions:        txnbuild.Preconditions{TimeBounds: txnbuild.NewInfiniteTimeout()},
})
if err != nil {
return xdr.ScVal{}, "", err
}

txB64, err := tx.Base64()
if err != nil {
return xdr.ScVal{}, "", err
}

resRaw, err := callSorobanRPC("simulateTransaction", map[string]string{
"transaction": txB64,
})
if err != nil {
return xdr.ScVal{}, "", err
}

var simRes struct {
Error   string `json:"error"`
Results []struct {
XDR string `json:"xdr"`
} `json:"results"`
}
if err := json.Unmarshal(resRaw, &simRes); err != nil {
return xdr.ScVal{}, "", err
}
if simRes.Error != "" {
if strings.Contains(strings.ToLower(simRes.Error), "missing") || strings.Contains(strings.ToLower(simRes.Error), "not found") {
return xdr.ScVal{}, "", fmt.Errorf("CONTRACT_NOT_DEPLOYED: %s", simRes.Error)
}
return xdr.ScVal{}, "", fmt.Errorf("SIMULATION_ERROR: %s", simRes.Error)
}
if len(simRes.Results) == 0 || simRes.Results[0].XDR == "" {
return xdr.ScVal{}, "", fmt.Errorf("SIMULATION_EMPTY_RESULT")
}

var retVal xdr.ScVal
if err := xdr.SafeUnmarshalBase64(simRes.Results[0].XDR, &retVal); err != nil {
return xdr.ScVal{}, "", err
}
return retVal, simRes.Results[0].XDR, nil
}

// assembleUnsignedSorobanTx fetches live account sequence from Horizon, simulates footprint/auth/fees on Soroban RPC, and returns final unsigned XDR
func assembleUnsignedSorobanTx(sourceAddr, fnName string, args []xdr.ScVal) (string, int64, error) {
if _, err := keypair.ParseAddress(sourceAddr); err != nil {
return "", 0, fmt.Errorf("INVALID_SOURCE_ADDRESS: %v", err)
}

hClient := &horizonclient.Client{HorizonURL: cfg.HorizonURL, HTTP: httpClient}
accDetail, err := hClient.AccountDetail(horizonclient.AccountRequest{AccountID: sourceAddr})
if err != nil {
return "", 0, fmt.Errorf("ACCOUNT_NOT_FUNDED: account %s not found on Stellar Testnet (%v)", sourceAddr, err)
}

seqNum := accDetail.Sequence

op, err := buildContractInvokeOp(cfg.ContractID, fnName, args)
if err != nil {
return "", 0, err
}

srcAcc := txnbuild.NewSimpleAccount(sourceAddr, seqNum)
initialTx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
SourceAccount:        &srcAcc,
IncrementSequenceNum: true,
Operations:           []txnbuild.Operation{op},
BaseFee:              txnbuild.MinBaseFee,
Preconditions:        txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(300)},
})
if err != nil {
return "", 0, err
}

initialB64, err := initialTx.Base64()
if err != nil {
return "", 0, err
}

simRaw, err := callSorobanRPC("simulateTransaction", map[string]string{
"transaction": initialB64,
})
if err != nil {
return "", 0, err
}

var simOut struct {
Error           string `json:"error"`
TransactionData string `json:"transactionData"`
MinResourceFee  string `json:"minResourceFee"`
Results         []struct {
Auth []string `json:"auth"`
XDR  string   `json:"xdr"`
} `json:"results"`
}
if err := json.Unmarshal(simRaw, &simOut); err != nil {
return "", 0, err
}
if simOut.Error != "" {
return "", 0, fmt.Errorf("SIMULATION_FAILED: %s", simOut.Error)
}

var sorobanData xdr.SorobanTransactionData
if err := xdr.SafeUnmarshalBase64(simOut.TransactionData, &sorobanData); err != nil {
return "", 0, fmt.Errorf("INVALID_SOROBAN_DATA: %v", err)
}

var authEntries []xdr.SorobanAuthorizationEntry
if len(simOut.Results) > 0 {
for _, authB64 := range simOut.Results[0].Auth {
var entry xdr.SorobanAuthorizationEntry
if err := xdr.SafeUnmarshalBase64(authB64, &entry); err != nil {
return "", 0, fmt.Errorf("INVALID_AUTH_ENTRY: %v", err)
}
authEntries = append(authEntries, entry)
}
}

resourceFee, _ := strconv.ParseInt(simOut.MinResourceFee, 10, 64)
totalFee := int64(txnbuild.MinBaseFee) + resourceFee + 5000

op.Auth = authEntries
op.Ext = xdr.TransactionExt{
V:           1,
SorobanData: &sorobanData,
}

// Rebuild with Soroban footprint, auth entries, and resource fee
var txEnv xdr.TransactionEnvelope
rawBytes, _ := base64.StdEncoding.DecodeString(initialB64)
_ = xdr.SafeUnmarshal(rawBytes, &txEnv)

txEnv.V1.Tx.Fee = xdr.Uint32(totalFee)
txEnv.V1.Tx.Operations[0].Body.InvokeHostFunctionOp.Auth = authEntries
txEnv.V1.Tx.Ext = xdr.TransactionExt{
V:           1,
SorobanData: &sorobanData,
}

finalXDR, err := xdr.MarshalBase64(txEnv)
if err != nil {
return "", 0, err
}
return finalXDR, seqNum + 1, nil
}

// --- HTTP Handlers ---

func handleConfig(w http.ResponseWriter, r *http.Request) {
writeJSON(w, http.StatusOK, cfg)
}

func handleAccountCheck(w http.ResponseWriter, r *http.Request) {
pubkey := strings.TrimSpace(r.URL.Query().Get("pubkey"))
if pubkey == "" {
writeJSON(w, http.StatusBadRequest, map[string]interface{}{
"status": "WALLET_DISCONNECTED",
"error":  "pubkey query parameter required",
})
return
}

hClient := &horizonclient.Client{HorizonURL: cfg.HorizonURL, HTTP: httpClient}
acc, err := hClient.AccountDetail(horizonclient.AccountRequest{AccountID: pubkey})
if err != nil {
writeJSON(w, http.StatusOK, map[string]interface{}{
"status":   "ACCOUNT_NOT_FUNDED",
"pubkey":   pubkey,
"funded":   false,
"xlm":      "0.0000000",
"sequence": "0",
"message":  "Account not found on Stellar Testnet. Fund via Friendbot before signing.",
})
return
}

xlmBal := "0.0000000"
for _, b := range acc.Balances {
if b.Asset.Type == "native" {
xlmBal = b.Balance
break
}
}

writeJSON(w, http.StatusOK, map[string]interface{}{
"status":   "ACCOUNT_READY",
"pubkey":   pubkey,
"funded":   true,
"xlm":      xlmBal,
"sequence": acc.Sequence,
})
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
farmer := r.URL.Query().Get("farmer")
if farmer == "" {
farmer = cfg.FarmerAddr
}
vendor := r.URL.Query().Get("vendor")
if vendor == "" {
vendor = cfg.VendorAddr
}

// 1. Verify Soroban RPC Health & Latest Ledger
healthRaw, err := callSorobanRPC("getHealth", nil)
if err != nil {
writeJSON(w, http.StatusBadGateway, map[string]interface{}{
"diagnostic_status": "RPC_UNAVAILABLE",
"error":             err.Error(),
})
return
}
var healthInfo struct {
Status       string `json:"status"`
LatestLedger uint32 `json:"latestLedger"`
}
_ = json.Unmarshal(healthRaw, &healthInfo)

// 2. Query Pool Liquidity on-chain
liqVal, _, err := simulateContractCall(cfg.AdminAddr, "get_pool_liquidity", []xdr.ScVal{})
if err != nil {
status := "RPC_UNAVAILABLE"
if strings.Contains(err.Error(), "CONTRACT_NOT_DEPLOYED") {
status = "CONTRACT_NOT_DEPLOYED"
}
writeJSON(w, http.StatusBadGateway, map[string]interface{}{
"diagnostic_status": status,
"error":             err.Error(),
})
return
}
poolLiquidity := scValI128ToString(liqVal)

// 3. Query Farmer Credit Profile on-chain
farmerScVal, err := makeAddressScVal(farmer)
if err != nil {
writeJSON(w, http.StatusBadRequest, map[string]interface{}{
"diagnostic_status": "INVALID_FARMER_ADDRESS",
"error":             err.Error(),
})
return
}
creditVal, _, err := simulateContractCall(cfg.AdminAddr, "get_farmer_credit", []xdr.ScVal{farmerScVal})
creditMap := map[string]interface{}{
"credit_limit": "0",
"used_credit":  "0",
"total_repaid": "0",
"active":       false,
}
if err == nil && creditVal.Type == xdr.ScValTypeScvMap && creditVal.Map != nil && *creditVal.Map != nil {
for _, entry := range **creditVal.Map {
if entry.Key.Type == xdr.ScValTypeScvSymbol && entry.Key.Sym != nil {
k := string(*entry.Key.Sym)
switch k {
case "credit_limit", "used_credit", "total_repaid":
creditMap[k] = scValI128ToString(entry.Val)
case "active":
if entry.Val.B != nil {
creditMap[k] = *entry.Val.B
}
}
}
}
}

// 4. Query Vendor Whitelist strictly from on-chain persistent storage
vendorWhitelisted := false
vendorCheckStatus := "UNVERIFIED"
if vendorScVal, vErr := makeAddressScVal(vendor); vErr == nil {
if wVal, _, wErr := simulateContractCall(cfg.AdminAddr, "is_vendor_whitelisted", []xdr.ScVal{vendorScVal}); wErr == nil {
if wVal.Type == xdr.ScValTypeScvBool && wVal.B != nil && *wVal.B {
vendorWhitelisted = true
vendorCheckStatus = "VERIFIED_ON_CHAIN"
} else {
vendorCheckStatus = "NOT_WHITELISTED_ON_CHAIN"
}
}
}

writeJSON(w, http.StatusOK, map[string]interface{}{
"diagnostic_status":   "RPC_HEALTHY",
"rpc_engine":          "Direct Soroban JSON-RPC + Stellar Go SDK (No CLI dependency)",
"network_passphrase":  cfg.NetworkPassphrase,
"latest_ledger":       healthInfo.LatestLedger,
"contract_id":         cfg.ContractID,
"contract_deployed":   true,
"pool_liquidity":      poolLiquidity,
"farmer_credit":       creditMap,
"vendor_whitelisted":  vendorWhitelisted,
"vendor_verify_state": vendorCheckStatus,
})
}

func handleBuildTx(w http.ResponseWriter, r *http.Request) {
if r.Method != http.MethodPost {
writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
return
}
var req struct {
Action        string `json:"action"`
SourceAccount string `json:"source_account"`
Farmer        string `json:"farmer"`
Vendor        string `json:"vendor"`
Buyer         string `json:"buyer"`
AmountStroops string `json:"amount_stroops"`
}
if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
return
}

if req.SourceAccount == "" {
writeJSON(w, http.StatusBadRequest, map[string]interface{}{
"diagnostic_status": "WALLET_DISCONNECTED",
"error":             "Connect a non-custodial Stellar wallet before building an authorized transaction.",
})
return
}

amtScVal, err := makeI128ScVal(req.AmountStroops)
if err != nil {
writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
return
}

var fnName string
var args []xdr.ScVal

switch req.Action {
case "spend_credit_at_vendor":
fnName = "spend_credit_at_vendor"
fSc, err1 := makeAddressScVal(req.Farmer)
vSc, err2 := makeAddressScVal(req.Vendor)
if err1 != nil || err2 != nil {
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid farmer or vendor address"})
return
}
args = []xdr.ScVal{fSc, vSc, amtScVal}

case "settle_harvest":
fnName = "settle_harvest"
bSc, err1 := makeAddressScVal(req.Buyer)
fSc, err2 := makeAddressScVal(req.Farmer)
if err1 != nil || err2 != nil {
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid buyer or farmer address"})
return
}
args = []xdr.ScVal{bSc, fSc, amtScVal}

default:
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported action"})
return
}

unsignedXDR, nextSeq, err := assembleUnsignedSorobanTx(req.SourceAccount, fnName, args)
if err != nil {
diag := "TX_BUILD_FAILED"
if strings.Contains(err.Error(), "ACCOUNT_NOT_FUNDED") {
diag = "ACCOUNT_NOT_FUNDED"
} else if strings.Contains(err.Error(), "RPC_UNAVAILABLE") {
diag = "RPC_UNAVAILABLE"
}
writeJSON(w, http.StatusBadRequest, map[string]interface{}{
"diagnostic_status": diag,
"error":             err.Error(),
})
return
}

writeJSON(w, http.StatusOK, map[string]interface{}{
"diagnostic_status":  "XDR_READY_FOR_WALLET_SIGNATURE",
"unsigned_xdr":       unsignedXDR,
"source_account":     req.SourceAccount,
"sequence_number":    nextSeq,
"network_passphrase": cfg.NetworkPassphrase,
"custody_model":      "100% non-custodial client-signed",
})
}

func handleSubmitTx(w http.ResponseWriter, r *http.Request) {
if r.Method != http.MethodPost {
writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
return
}
var req struct {
SignedXDR string `json:"signed_xdr"`
}
if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.SignedXDR) == "" {
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "signed_xdr required"})
return
}

sendRaw, err := callSorobanRPC("sendTransaction", map[string]string{
"transaction": req.SignedXDR,
})
if err != nil {
writeJSON(w, http.StatusBadGateway, map[string]interface{}{
"diagnostic_status": "RPC_UNAVAILABLE",
"error":             err.Error(),
})
return
}

var sendOut struct {
Status      string `json:"status"`
Hash        string `json:"hash"`
ErrorResult string `json:"errorResultXdr"`
}
_ = json.Unmarshal(sendRaw, &sendOut)

if sendOut.Status == "ERROR" || sendOut.Hash == "" {
writeJSON(w, http.StatusBadRequest, map[string]interface{}{
"diagnostic_status": "TX_FAILED",
"rpc_status":        sendOut.Status,
"error_result_xdr":  sendOut.ErrorResult,
})
return
}

// Poll getTransaction for deterministic ledger confirmation (up to 12 seconds)
finalStatus := "PENDING"
var ledger uint32
for i := 0; i < 8; i++ {
time.Sleep(1500 * time.Millisecond)
getRaw, gErr := callSorobanRPC("getTransaction", map[string]string{
"hash": sendOut.Hash,
})
if gErr != nil {
continue
}
var txInfo struct {
Status string `json:"status"`
Ledger uint32 `json:"ledger"`
}
if json.Unmarshal(getRaw, &txInfo) == nil && txInfo.Status != "NOT_FOUND" {
finalStatus = txInfo.Status
ledger = txInfo.Ledger
break
}
}

diag := "TX_SUBMITTED_PENDING"
httpCode := http.StatusOK
if finalStatus == "SUCCESS" {
diag = "TX_CONFIRMED"
} else if finalStatus == "FAILED" {
diag = "TX_FAILED"
httpCode = http.StatusBadRequest
}

writeJSON(w, httpCode, map[string]interface{}{
"diagnostic_status": diag,
"tx_status":         finalStatus,
"hash":              sendOut.Hash,
"ledger":            ledger,
"explorer_url":      fmt.Sprintf("https://stellar.expert/explorer/testnet/tx/%s", sendOut.Hash),
})
}

// handleGaianPayoutBridge exposes clean Gaian API interface without generating fake quotes when unconfigured
func handleGaianPayoutBridge(w http.ResponseWriter, r *http.Request) {
if r.Method != http.MethodPost {
writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
return
}
var req struct {
FarmerAddr  string  `json:"farmer_addr"`
AmountXLM   float64 `json:"amount_xlm"`
BankOrQRIS  string  `json:"bank_or_qris"`
AccountDest string  `json:"account_dest"`
}
if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
return
}

if !cfg.GaianConfigured {
writeJSON(w, http.StatusNotImplemented, map[string]interface{}{
"diagnostic_status": "PROTOTYPE_UNCONFIGURED",
"provider":          "Gaian Payment Network (Local Fiat / QRIS Off-Ramp)",
"operational":       false,
"message":           "Gaian API credentials (GAIAN_API_URL / GAIAN_API_KEY) are not configured on this Testnet deployment. No live fiat quote or QRIS settlement is executed.",
"requested_payload": map[string]interface{}{
"farmer_addr":      req.FarmerAddr,
"amount_xlm":       req.AmountXLM,
"destination_rail": req.BankOrQRIS,
"destination_acct": req.AccountDest,
},
"gaian_docs": "https://developer.gaian.network/v2/introduction",
})
return
}

writeJSON(w, http.StatusOK, map[string]interface{}{
"diagnostic_status": "GAIAN_INTERFACE_READY",
"provider":          "Gaian Payment Network",
"operational":       true,
})
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
w.Header().Set("Content-Type", "application/json")
w.WriteHeader(status)
_ = json.NewEncoder(w).Encode(data)
}

func main() {
initConfig()

mux := http.NewServeMux()
mux.HandleFunc("/api/config", handleConfig)
mux.HandleFunc("/api/account", handleAccountCheck)
mux.HandleFunc("/api/status", handleStatus)
mux.HandleFunc("/api/tx/build", handleBuildTx)
mux.HandleFunc("/api/tx/submit", handleSubmitTx)
mux.HandleFunc("/api/gaian/quote", handleGaianPayoutBridge)

fs := http.FileServer(http.Dir("/mnt/data/hackathon-stellar/relayer/static"))
mux.Handle("/", fs)

addr := "127.0.0.1:8895"
log.Printf("AgroVault Non-Custodial RPC & Dashboard Server running on http://%s (Contract: %s)", addr, cfg.ContractID)
log.Fatal(http.ListenAndServe(addr, mux))
}
