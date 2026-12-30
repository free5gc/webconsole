package WebUI

import (
	"encoding/hex"
	"fmt"

	"github.com/free5gc/openapi/models"
	"github.com/free5gc/util/milenage"
)

// keyHexLen is the length of K, OP and OPc (128 bits) in hex digits.
const keyHexLen = 32

// checkKey reports a K or OPc that is not 128 bits in hex. The error doesn't
// contain the value.
func checkKey(name, value string) error {
	if len(value) != keyHexLen {
		return fmt.Errorf("WebAuthenticationSubscription %s has %d characters, not %d", name, len(value), keyHexLen)
	}
	if _, err := hex.DecodeString(value); err != nil {
		return fmt.Errorf("WebAuthenticationSubscription %s is not hexadecimal", name)
	}
	return nil
}

func WebAuthSubToModels(
	webAuth WebAuthenticationSubscription,
) (*models.Udr_DR_AuthenticationSubscription, error) {
	if webAuth.PermanentKey == nil {
		return nil, fmt.Errorf("WebAuthenticationSubscription PermanentKey is nil")
	}
	if err := checkKey("PermanentKey", webAuth.PermanentKey.PermanentKeyValue); err != nil {
		return nil, err
	}
	if webAuth.Opc == nil && webAuth.Milenage == nil {
		return nil, fmt.Errorf("WebAuthenticationSubscription OPc & Milenage are nil")
	}
	var encOpc string
	if webAuth.Opc != nil && webAuth.Opc.OpcValue != "" {
		encOpc = webAuth.Opc.OpcValue
	} else if webAuth.Milenage != nil && webAuth.Milenage.Op != nil && webAuth.Milenage.Op.OpValue != "" {
		opc, err := milenage.GenerateOPcFromHex(webAuth.PermanentKey.PermanentKeyValue, webAuth.Milenage.Op.OpValue)
		if err != nil {
			return nil, err
		}
		encOpc = opc
	} else {
		return nil, fmt.Errorf("WebAuthenticationSubscription OPc OP not found")
	}
	if err := checkKey("OPc", encOpc); err != nil {
		return nil, err
	}

	authSub := &models.Udr_DR_AuthenticationSubscription{
		AuthenticationMethod: webAuth.AuthenticationMethod,
		EncOpcKey:            encOpc,
		EncPermanentKey:      webAuth.PermanentKey.PermanentKeyValue,
		SequenceNumber: &models.Udr_DR_SequenceNumber{
			SqnScheme: models.Udr_DR_SqnScheme_GENERAL,
			Sqn:       webAuth.SequenceNumber,
		},
		AuthenticationManagementField: webAuth.AuthenticationManagementField,
	}
	return authSub, nil
}
