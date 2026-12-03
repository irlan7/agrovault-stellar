package main

import (
"bufio"
"bytes"
"encoding/json"
"fmt"
"io"
"log"
"net/http"
"os"
"os/exec"
"strings"
"time"
)

type Config struct {
Network    string `json:"network"`
RPCURL     string `json:"rpc_url"`
ContractID string `json:"contract_id"`
XLMSacID   string `json:"xlm_sac_id"`
AdminAddr  string `json:"admin_addr"`
FarmerAddr string `json:"farmer_addr"`
VendorAddr string `json:"vendor_addr"`
}

var cfg Config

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
os.Setenv(parts[0], parts[1])
}
}
}

func initConfig() {
loadEnv("/mnt/data/hackathon-stellar/.env")
cfg = Config{
Network:    getEnv("NETWORK", "testnet"),
RPCURL:     getEnv("RPC_URL", "https://soroban-testnet.stellar.org"),
ContractID: getEnv("CONTRACT_ID", "CAKGXK7DJ5MH6BCFHDUTEUB7HQT5DWPKZ2HPTYNIIEMLUD5VNUB6OWKA"),
XLMSacID:   getEnv("XLM_SAC_ID", "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"),
AdminAddr:  getEnv("ADMIN_ADDR", "GCIJFVXR62VE6T32GHUVNERVYDZRXQCN3FBRVCO27HCKATZ45JNOHNDU"),
FarmerAddr: getEnv("FARMER_ADDR", "GBCTPXXZDVKTUPYFWVH6VLMFYR6KNAZ4OPX3HRDDHYFV67PM7IM7T44I"),
VendorAddr: getEnv("VENDOR_ADDR", "GABN6OAQ6DOCAJGTIKVJ7NAWAPVRGYTKDXSMFM45CPPOVXQFK4CWVYA4"),
}
}

func getEnv(key, fallback string) string {
if v := os.Getenv(key); v != "" {
return v
}
return fallback
}

// runReadOnlyInvoke mengeksekusi simulasi read-only Soroban tanpa private key
func runReadOnlyInvoke(args ...string) (string, error) {
baseArgs := []string{
"contract", "invoke",
"--id", cfg.ContractID,
"--source-account", cfg.AdminAddr,
"--network", cfg.Network,
"--",
}
fullArgs := append(baseArgs, args...)
cmd := exec.Command("stellar", fullArgs...)
var stdout, stderr bytes.Buffer
cmd.Stdout = &stdout
cmd.Stderr = &stderr
if err := cmd.Run(); err != nil {
return "", fmt.Errorf("%v: %s", err, stderr.String())
}
return strings.TrimSpace(stdout.String()), nil
}

// buildUnsignedXDR membangun transaksi XDR mentah (--build-only) untuk ditandatangani non-kustodial di browser
func buildUnsignedXDR(sourceAddr string, fnArgs ...string) (string, error) {
baseArgs := []string{
"contract", "invoke",
"--id", cfg.ContractID,
"--source-account", sourceAddr,
"--network", cfg.Network,
"--build-only",
"--",
}
fullArgs := append(baseArgs, fnArgs...)
cmd := exec.Command("stellar", fullArgs...)
var stdout, stderr bytes.Buffer
cmd.Stdout = &stdout
cmd.Stderr = &stderr
if err := cmd.Run(); err != nil {
return "", fmt.Errorf("%v: %s", err, stderr.String())
}
return strings.TrimSpace(stdout.String()), nil
}

func handleConfig(w http.ResponseWriter, r *http.Request) {
writeJSON(w, http.StatusOK, cfg)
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

liqRaw, err := runReadOnlyInvoke("get_pool_liquidity")
if err != nil {
writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
return
}
liqStr := strings.Trim(liqRaw, `"`)

creditRaw, err := runReadOnlyInvoke("get_farmer_credit", "--farmer", farmer)
if err != nil {
writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
return
}

vendorRaw, _ := runReadOnlyInvoke("is_vendor_whitelisted", "--vendor", vendor)

var creditObj map[string]interface{}
_ = json.Unmarshal([]byte(creditRaw), &creditObj)

writeJSON(w, http.StatusOK, map[string]interface{}{
"network":            cfg.Network,
"contract_id":        cfg.ContractID,
"pool_liquidity":     liqStr,
"farmer":             farmer,
"farmer_credit":      creditObj,
"vendor":             vendor,
"vendor_whitelisted": vendorRaw == "true",
"timestamp":          time.Now().UTC().Format(time.RFC3339),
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

var xdr string
var err error
switch req.Action {
case "spend_credit_at_vendor":
src := req.SourceAccount
if src == "" {
src = req.Farmer
}
xdr, err = buildUnsignedXDR(src,
"spend_credit_at_vendor",
"--farmer", req.Farmer,
"--vendor", req.Vendor,
"--amount", req.AmountStroops,
)
case "settle_harvest":
src := req.SourceAccount
if src == "" {
src = req.Buyer
}
xdr, err = buildUnsignedXDR(src,
"settle_harvest",
"--buyer", req.Buyer,
"--farmer", req.Farmer,
"--harvest_amount", req.AmountStroops,
)
default:
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported action"})
return
}

if err != nil {
writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
return
}

writeJSON(w, http.StatusOK, map[string]string{
"unsigned_xdr":       xdr,
"network_passphrase": "Test SDF Network ; September 2015",
"custody_model":      "non-custodial-client-signed",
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
if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SignedXDR == "" {
writeJSON(w, http.StatusBadRequest, map[string]string{"error": "signed_xdr required"})
return
}

rpcPayload := map[string]interface{}{
"jsonrpc": "2.0",
"id":      1,
"method":  "sendTransaction",
"params": map[string]string{
"transaction": req.SignedXDR,
},
}
bodyBytes, _ := json.Marshal(rpcPayload)
resp, err := http.Post(cfg.RPCURL, "application/json", bytes.NewReader(bodyBytes))
if err != nil {
writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
return
}
defer resp.Body.Close()
rawResp, _ := io.ReadAll(resp.Body)
w.Header().Set("Content-Type", "application/json")
w.WriteHeader(http.StatusOK)
w.Write(rawResp)
}

// handleGaianPayoutBridge memfasilitasi settlement profit bersih petani ke QRIS/Rekening Bank Lokal (Track 2 Gaian Integration)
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
// Simulasi payload standar Gaian Off-Ramp API (IDR / Local Bank Rail)
estimatedIDR := req.AmountXLM * 1620.0
writeJSON(w, http.StatusOK, map[string]interface{}{
"provider":         "Gaian Payment Network (Stellar Off-Ramp)",
"status":           "READY_FOR_NON_CUSTODIAL_SETTLEMENT",
"source_asset":     "XLM (Stellar Testnet SAC)",
"source_amount":    req.AmountXLM,
"destination_rail": req.BankOrQRIS,
"destination_acct": req.AccountDest,
"estimated_fiat":   fmt.Sprintf("Rp %.0f", estimatedIDR),
"gaian_docs":       "https://developer.gaian.network/v2/introduction",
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
mux.HandleFunc("/api/status", handleStatus)
mux.HandleFunc("/api/tx/build", handleBuildTx)
mux.HandleFunc("/api/tx/submit", handleSubmitTx)
mux.HandleFunc("/api/gaian/quote", handleGaianPayoutBridge)

fs := http.FileServer(http.Dir("/mnt/data/hackathon-stellar/relayer/static"))
mux.Handle("/", fs)

addr := "127.0.0.1:8895"
log.Printf("AgroVault Non-Custodial RPC & Dashboard Server running on http://0.0.0.0%s (Contract: %s)", addr, cfg.ContractID)
log.Fatal(http.ListenAndServe(addr, mux))
}
