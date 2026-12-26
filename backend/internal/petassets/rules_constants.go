package petassets

const (
	settingKeyPetInteractionRules = "pet_interaction_rules_json"
	defaultRulesFileName          = "default-rules.json"

	MaxPetInteractionRules       = 128
	MaxPetStateVars              = 32
	MaxPetRuleTriggers           = 8
	MaxPetRuleConditions         = 8
	MaxPetRuleEffects            = 8
	MaxPetRuleSteps              = 16
	MaxInteractiveExitConditions = 4

	minStepDurationMS        = 200
	maxStepDurationMS        = 60000
	minRuleCooldownMS        = 0
	maxRuleCooldownMS        = 86400000
	minRuleWeight            = 1
	maxRuleWeight            = 100
	maxRuleNameRunes         = 80
	maxStateVarLabelRunes    = 40
	maxStateVarStringRunes   = 64
	maxStateVarDecayMS       = 86400000
	maxHudIconRunes          = 8
	maxHudTextRunes          = 40
	maxPanelLabelRunes       = 24
	maxPanelIconRunes        = 8
	maxStepBubbleTextRunes   = 240
	maxQuickActionLabelRunes = 40
	maxRuleStepEquipItems    = 5
	maxScheduleTimes         = 24
	maxDefaultRulesBytes     = 2 * 1024 * 1024

	// Standardized trigger parameter bounds aligned 1:1 with frontend PET_TRIGGER_LIMITS.
	MinOrbitTurns      = 0.5
	MaxOrbitTurns      = 20.0
	MinOrbitWindowMS   = 500
	MaxOrbitWindowMS   = 60000
	MinHoverDurationMS = 100
	MaxHoverDurationMS = 600000
	MinIdleIntervalMS  = 1000
	MaxIdleIntervalMS  = 3600000
	MaxLunarMonthDay   = 30
)
