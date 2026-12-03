#![no_std]

use soroban_sdk::{
    contract, contracterror, contractimpl, contracttype, symbol_short, token, Address, Env,
};

const INSTANCE_LIFETIME_THRESHOLD: u32 = 17_280;
const INSTANCE_BUMP_AMOUNT: u32 = 518_400;

const PERSISTENT_LIFETIME_THRESHOLD: u32 = 17_280;
const PERSISTENT_BUMP_AMOUNT: u32 = 518_400;

#[contracterror]
#[derive(Copy, Clone, Debug, Eq, PartialEq, PartialOrd, Ord)]
#[repr(u32)]
pub enum AgroVaultError {
    AlreadyInitialized = 1,
    NotInitialized = 2,
    InvalidAmount = 3,
    VendorNotWhitelisted = 4,
    FarmerCreditNotFound = 5,
    ExceedsCreditLimit = 6,
    InsufficientPoolLiquidity = 7,
    MathOverflow = 8,
}

#[contracttype]
#[derive(Clone, Debug, Eq, PartialEq)]
pub enum DataKey {
    Admin,
    Token,
    PoolLiquidity,
    Vendor(Address),
    FarmerCredit(Address),
}

#[contracttype]
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct CreditProfile {
    pub credit_limit: i128,
    pub used_credit: i128,
    pub total_repaid: i128,
    pub active: bool,
}

#[contract]
pub struct AgroVaultContract;

#[contractimpl]
impl AgroVaultContract {
    pub fn initialize(
        env: Env,
        admin: Address,
        token_address: Address,
    ) -> Result<(), AgroVaultError> {
        if env.storage().instance().has(&DataKey::Admin) {
            return Err(AgroVaultError::AlreadyInitialized);
        }

        admin.require_auth();

        env.storage().instance().set(&DataKey::Admin, &admin);
        env.storage().instance().set(&DataKey::Token, &token_address);
        env.storage().instance().set(&DataKey::PoolLiquidity, &0_i128);

        Self::bump_instance(&env);

        env.events().publish((symbol_short!("init"), admin), token_address);
        Ok(())
    }

    pub fn add_vendor(env: Env, vendor: Address) -> Result<(), AgroVaultError> {
        let admin = Self::get_admin(&env)?;
        admin.require_auth();

        let key = DataKey::Vendor(vendor.clone());
        env.storage().persistent().set(&key, &true);
        Self::bump_persistent(&env, &key);
        Self::bump_instance(&env);

        env.events().publish((symbol_short!("vendor"), symbol_short!("added")), vendor);
        Ok(())
    }

    pub fn is_vendor_whitelisted(env: Env, vendor: Address) -> bool {
        let key = DataKey::Vendor(vendor);
        if let Some(status) = env.storage().persistent().get::<DataKey, bool>(&key) {
            Self::bump_persistent(&env, &key);
            status
        } else {
            false
        }
    }

    pub fn grant_credit(
        env: Env,
        farmer: Address,
        credit_limit: i128,
    ) -> Result<(), AgroVaultError> {
        let admin = Self::get_admin(&env)?;
        admin.require_auth();

        if credit_limit <= 0 {
            return Err(AgroVaultError::InvalidAmount);
        }

        let key = DataKey::FarmerCredit(farmer.clone());
        let mut profile = env
            .storage()
            .persistent()
            .get::<DataKey, CreditProfile>(&key)
            .unwrap_or(CreditProfile {
                credit_limit: 0,
                used_credit: 0,
                total_repaid: 0,
                active: true,
            });

        if credit_limit < profile.used_credit {
            return Err(AgroVaultError::InvalidAmount);
        }

        profile.credit_limit = credit_limit;
        profile.active = true;

        env.storage().persistent().set(&key, &profile);
        Self::bump_persistent(&env, &key);
        Self::bump_instance(&env);

        env.events().publish(
            (symbol_short!("credit"), symbol_short!("granted")),
            (farmer, credit_limit),
        );
        Ok(())
    }

    pub fn get_farmer_credit(env: Env, farmer: Address) -> Result<CreditProfile, AgroVaultError> {
        let key = DataKey::FarmerCredit(farmer);
        let profile = env
            .storage()
            .persistent()
            .get::<DataKey, CreditProfile>(&key)
            .ok_or(AgroVaultError::FarmerCreditNotFound)?;

        Self::bump_persistent(&env, &key);
        Ok(profile)
    }

    pub fn deposit_liquidity(
        env: Env,
        lender: Address,
        amount: i128,
    ) -> Result<i128, AgroVaultError> {
        if amount <= 0 {
            return Err(AgroVaultError::InvalidAmount);
        }

        lender.require_auth();

        let token_addr = Self::get_token(&env)?;
        let token_client = token::Client::new(&env, &token_addr);

        token_client.transfer(&lender, &env.current_contract_address(), &amount);

        let current_liq: i128 = env
            .storage()
            .instance()
            .get(&DataKey::PoolLiquidity)
            .unwrap_or(0);
        let new_liq = current_liq
            .checked_add(amount)
            .ok_or(AgroVaultError::MathOverflow)?;

        env.storage()
            .instance()
            .set(&DataKey::PoolLiquidity, &new_liq);
        Self::bump_instance(&env);

        env.events()
            .publish((symbol_short!("vault"), symbol_short!("deposit")), (lender, amount));
        Ok(new_liq)
    }

    pub fn get_pool_liquidity(env: Env) -> i128 {
        Self::bump_instance(&env);
        env.storage()
            .instance()
            .get(&DataKey::PoolLiquidity)
            .unwrap_or(0)
    }

    pub fn spend_credit_at_vendor(
        env: Env,
        farmer: Address,
        vendor: Address,
        amount: i128,
    ) -> Result<CreditProfile, AgroVaultError> {
        if amount <= 0 {
            return Err(AgroVaultError::InvalidAmount);
        }

        farmer.require_auth();

        let vendor_key = DataKey::Vendor(vendor.clone());
        let is_whitelisted = env
            .storage()
            .persistent()
            .get::<DataKey, bool>(&vendor_key)
            .unwrap_or(false);
        if !is_whitelisted {
            return Err(AgroVaultError::VendorNotWhitelisted);
        }
        Self::bump_persistent(&env, &vendor_key);

        let credit_key = DataKey::FarmerCredit(farmer.clone());
        let mut profile = env
            .storage()
            .persistent()
            .get::<DataKey, CreditProfile>(&credit_key)
            .ok_or(AgroVaultError::FarmerCreditNotFound)?;

        let new_used = profile
            .used_credit
            .checked_add(amount)
            .ok_or(AgroVaultError::MathOverflow)?;
        if !profile.active || new_used > profile.credit_limit {
            return Err(AgroVaultError::ExceedsCreditLimit);
        }

        let current_liq: i128 = env
            .storage()
            .instance()
            .get(&DataKey::PoolLiquidity)
            .unwrap_or(0);
        if current_liq < amount {
            return Err(AgroVaultError::InsufficientPoolLiquidity);
        }

        profile.used_credit = new_used;
        let updated_liq = current_liq - amount;

        env.storage().persistent().set(&credit_key, &profile);
        env.storage()
            .instance()
            .set(&DataKey::PoolLiquidity, &updated_liq);

        Self::bump_persistent(&env, &credit_key);
        Self::bump_instance(&env);

        let token_addr = Self::get_token(&env)?;
        let token_client = token::Client::new(&env, &token_addr);
        token_client.transfer(&env.current_contract_address(), &vendor, &amount);

        env.events().publish(
            (symbol_short!("credit"), symbol_short!("spent")),
            (farmer, vendor, amount),
        );

        Ok(profile)
    }

    pub fn settle_harvest(
        env: Env,
        buyer: Address,
        farmer: Address,
        harvest_amount: i128,
    ) -> Result<(i128, i128), AgroVaultError> {
        if harvest_amount <= 0 {
            return Err(AgroVaultError::InvalidAmount);
        }

        buyer.require_auth();

        let credit_key = DataKey::FarmerCredit(farmer.clone());
        let mut profile = env
            .storage()
            .persistent()
            .get::<DataKey, CreditProfile>(&credit_key)
            .ok_or(AgroVaultError::FarmerCreditNotFound)?;

        let repayment = if profile.used_credit >= harvest_amount {
            harvest_amount
        } else {
            profile.used_credit
        };
        let farmer_profit = harvest_amount - repayment;

        profile.used_credit -= repayment;
        profile.total_repaid = profile
            .total_repaid
            .checked_add(repayment)
            .ok_or(AgroVaultError::MathOverflow)?;

        let current_liq: i128 = env
            .storage()
            .instance()
            .get(&DataKey::PoolLiquidity)
            .unwrap_or(0);
        let updated_liq = current_liq
            .checked_add(repayment)
            .ok_or(AgroVaultError::MathOverflow)?;

        env.storage().persistent().set(&credit_key, &profile);
        env.storage()
            .instance()
            .set(&DataKey::PoolLiquidity, &updated_liq);

        Self::bump_persistent(&env, &credit_key);
        Self::bump_instance(&env);

        let token_addr = Self::get_token(&env)?;
        let token_client = token::Client::new(&env, &token_addr);
        let contract_addr = env.current_contract_address();

        token_client.transfer(&buyer, &contract_addr, &harvest_amount);

        if farmer_profit > 0 {
            token_client.transfer(&contract_addr, &farmer, &farmer_profit);
        }

        env.events().publish(
            (symbol_short!("harvest"), symbol_short!("settled")),
            (buyer, farmer, repayment, farmer_profit),
        );

        Ok((repayment, farmer_profit))
    }

    fn get_admin(env: &Env) -> Result<Address, AgroVaultError> {
        env.storage()
            .instance()
            .get(&DataKey::Admin)
            .ok_or(AgroVaultError::NotInitialized)
    }

    fn get_token(env: &Env) -> Result<Address, AgroVaultError> {
        env.storage()
            .instance()
            .get(&DataKey::Token)
            .ok_or(AgroVaultError::NotInitialized)
    }

    fn bump_instance(env: &Env) {
        env.storage()
            .instance()
            .extend_ttl(INSTANCE_LIFETIME_THRESHOLD, INSTANCE_BUMP_AMOUNT);
    }

    fn bump_persistent(env: &Env, key: &DataKey) {
        if env.storage().persistent().has(key) {
            env.storage().persistent().extend_ttl(
                key,
                PERSISTENT_LIFETIME_THRESHOLD,
                PERSISTENT_BUMP_AMOUNT,
            );
        }
    }
}

#[cfg(test)]
mod test;
