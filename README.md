# AgroVault — Programmable Agricultural Supply-Chain Payments & Atomic Harvest Settlement on Stellar

**AgroVault** is a non-custodial, programmable supply-chain payment rail built on **Stellar Soroban** to eliminate credit diversion in smallholder agricultural financing and automate harvest revenue splits.

---

## 1. Pitch Summary (Executive Overview)

Smallholder farmers frequently struggle to access working capital because traditional lenders face high default risks from **loan diversion** (cash loans spent outside farming inputs) and **manual harvest collection**.

**AgroVault** solves this by turning agricultural credit into **programmable, purpose-bound payments** on Stellar:
1. **Zero Fund Diversion:** Liquidity providers fund a Soroban smart contract vault using **Stellar Asset Contracts (SAC)**. Approved farmers spend their credit limit exclusively at **whitelisted agricultural input vendors** (fertilizer and seed kiosks). Funds move directly from the Vault to the vendor—the farmer never handles raw cash.
2. **Atomic Harvest Settlement:** When an off-taker purchases the harvest and signs the settlement transaction, Soroban atomically splits the payment in one transaction: repaying utilized credit back to the Vault and routing net profit directly to the farmer's wallet.
3. **Local Fiat / QRIS Off-Ramp Bridge:** Integrated with the **Gaian Payment Network** quote rail so farmers can convert net XLM/USDC harvest profits directly to local Indonesian bank accounts or QRIS merchants.

---

## 2. Non-Custodial Security & Trust Model

- **Zero Server Custody:** The Go backend (`relayer/main.go`) operates strictly as a **read-only Soroban RPC indexer** and **unsigned XDR transaction builder**. It stores zero user private keys, deployer secrets, or custodial wallets.
- **Client-Side Authorization:** Every state-mutating Soroban invocation enforces `require_auth()` and is signed directly by the user's non-custodial wallet (Freighter / Passkey Smart Wallet).
- **Explicit Trigger Architecture:** Because Soroban contracts are passive, settlement is deterministically triggered when the harvest off-taker signs and broadcasts `settle_harvest`.
- **Ledger TTL Management:** All `Instance` and `Persistent` storage entries implement automatic `extend_ttl` thresholds to prevent state archival.

---

## 3. Live Stellar Testnet Deployment

- **Network:** Stellar Testnet (`Test SDF Network ; September 2015`)
- **AgroVault Contract ID:** `CAKGXK7DJ5MH6BCFHDUTEUB7HQT5DWPKZ2HPTYNIIEMLUD5VNUB6OWKA`
- **Explorer Link:** [View on Stellar Expert](https://stellar.expert/explorer/testnet/contract/CAKGXK7DJ5MH6BCFHDUTEUB7HQT5DWPKZ2HPTYNIIEMLUD5VNUB6OWKA)
- **Asset (Native XLM SAC):** `CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC`
- **Verified Initialization Tx:** `53674de106770723365a184d3a4f0fbc0370ca059511a5ce4790fed06c23eecf`
- **Verified Liquidity Deposit Tx (5,000 XLM):** `274f0018229776afd63114f94e3caba1e324fe5ad9a2f334acead00434d332aa`

---

## 4. Architecture & Project Structure

```text
hackathon-stellar/
├── contracts/
│   ├── Cargo.toml          # soroban-sdk v22.0.0 release-optimized configuration
│   └── src/
│       ├── lib.rs          # AgroVault Soroban smart contract (SAC transfers, whitelist, auto-split)
│       └── test.rs         # End-to-end unit tests (full lifecycle, security rejections, partial repayment)
├── relayer/
│   ├── go.mod
│   ├── main.go             # Non-custodial read-only RPC proxy, unsigned XDR builder & Gaian quote bridge
│   └── static/
│       └── index.html      # Interactive Web3 dashboard with Freighter wallet integration
└── README.md
cd contracts
cargo test
stellar contract build
cd relayer
go run main.go
# Open http://localhost:8891 in your browser
