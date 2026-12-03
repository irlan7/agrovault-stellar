#![cfg(test)]

use super::*;
use soroban_sdk::{
    testutils::Address as _,
    token::{Client as TokenClient, StellarAssetClient},
    Address, Env,
};

struct TestEnv<'a> {
    env: Env,
    admin: Address,
    lender: Address,
    farmer: Address,
    vendor: Address,
    unregistered_vendor: Address,
    buyer: Address,
    token_client: TokenClient<'a>,
    contract_client: AgroVaultContractClient<'a>,
}

fn setup_test_env<'a>() -> TestEnv<'a> {
    let env = Env::default();
    env.mock_all_auths();

    let admin = Address::generate(&env);
    let lender = Address::generate(&env);
    let farmer = Address::generate(&env);
    let vendor = Address::generate(&env);
    let unregistered_vendor = Address::generate(&env);
    let buyer = Address::generate(&env);

    let token_admin = Address::generate(&env);
    let sac = env.register_stellar_asset_contract_v2(token_admin.clone());
    let token_addr = sac.address();
    let token_client = TokenClient::new(&env, &token_addr);
    let sac_admin_client = StellarAssetClient::new(&env, &token_addr);

    sac_admin_client.mint(&lender, &100_000_000_000);
    sac_admin_client.mint(&buyer, &200_000_000_000);

    let contract_id = env.register(AgroVaultContract, ());
    let contract_client = AgroVaultContractClient::new(&env, &contract_id);
    contract_client.initialize(&admin, &token_addr);

    TestEnv {
        env,
        admin,
        lender,
        farmer,
        vendor,
        unregistered_vendor,
        buyer,
        token_client,
        contract_client,
    }
}

#[test]
fn test_full_agrovault_lifecycle() {
    let t = setup_test_env();

    let pool_liq = t.contract_client.deposit_liquidity(&t.lender, &50_000_000_000);
    assert_eq!(pool_liq, 50_000_000_000);
    assert_eq!(t.token_client.balance(&t.contract_client.address), 50_000_000_000);

    assert_eq!(t.contract_client.is_vendor_whitelisted(&t.vendor), false);
    t.contract_client.add_vendor(&t.vendor);
    assert_eq!(t.contract_client.is_vendor_whitelisted(&t.vendor), true);

    t.contract_client.grant_credit(&t.farmer, &10_000_000_000);
    let profile = t.contract_client.get_farmer_credit(&t.farmer);
    assert_eq!(profile.credit_limit, 10_000_000_000);
    assert_eq!(profile.used_credit, 0);

    let updated_profile = t.contract_client.spend_credit_at_vendor(
        &t.farmer,
        &t.vendor,
        &4_000_000_000,
    );
    assert_eq!(updated_profile.used_credit, 4_000_000_000);

    assert_eq!(t.token_client.balance(&t.farmer), 0);
    assert_eq!(t.token_client.balance(&t.vendor), 4_000_000_000);
    assert_eq!(t.contract_client.get_pool_liquidity(), 46_000_000_000);

    let (repaid, profit) = t.contract_client.settle_harvest(
        &t.buyer,
        &t.farmer,
        &15_000_000_000,
    );
    assert_eq!(repaid, 4_000_000_000);
    assert_eq!(profit, 11_000_000_000);

    assert_eq!(t.token_client.balance(&t.farmer), 11_000_000_000);
    assert_eq!(t.contract_client.get_pool_liquidity(), 50_000_000_000);
    assert_eq!(t.token_client.balance(&t.contract_client.address), 50_000_000_000);

    let final_profile = t.contract_client.get_farmer_credit(&t.farmer);
    assert_eq!(final_profile.used_credit, 0);
    assert_eq!(final_profile.total_repaid, 4_000_000_000);
}

#[test]
#[should_panic(expected = "Error(Contract, #4)")]
fn test_reject_unwhitelisted_vendor() {
    let t = setup_test_env();
    t.contract_client.deposit_liquidity(&t.lender, &50_000_000_000);
    t.contract_client.grant_credit(&t.farmer, &10_000_000_000);

    t.contract_client.spend_credit_at_vendor(
        &t.farmer,
        &t.unregistered_vendor,
        &1_000_000_000,
    );
}

#[test]
#[should_panic(expected = "Error(Contract, #6)")]
fn test_reject_exceeding_credit_limit() {
    let t = setup_test_env();
    t.contract_client.deposit_liquidity(&t.lender, &50_000_000_000);
    t.contract_client.add_vendor(&t.vendor);
    t.contract_client.grant_credit(&t.farmer, &5_000_000_000);

    t.contract_client.spend_credit_at_vendor(
        &t.farmer,
        &t.vendor,
        &6_000_000_000,
    );
}

#[test]
fn test_partial_harvest_repayment() {
    let t = setup_test_env();
    t.contract_client.deposit_liquidity(&t.lender, &50_000_000_000);
    t.contract_client.add_vendor(&t.vendor);
    t.contract_client.grant_credit(&t.farmer, &10_000_000_000);

    t.contract_client
        .spend_credit_at_vendor(&t.farmer, &t.vendor, &8_000_000_000);

    let (repaid, profit) = t
        .contract_client
        .settle_harvest(&t.buyer, &t.farmer, &5_000_000_000);

    assert_eq!(repaid, 5_000_000_000);
    assert_eq!(profit, 0);
    assert_eq!(t.token_client.balance(&t.farmer), 0);

    let profile = t.contract_client.get_farmer_credit(&t.farmer);
    assert_eq!(profile.used_credit, 3_000_000_000);
    assert_eq!(profile.total_repaid, 5_000_000_000);
}
