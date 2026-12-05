package chat

import (
	"fmt"

	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/internal/intent"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/shopspring/decimal"
)

const (
	btnMenuRate    = "menu:rate"
	btnMenuQuote   = "menu:quote"
	btnMenuSupport = "menu:support"

	btnDirectionGH = "dir:" + intent.DirectionGHToCI
	btnDirectionCI = "dir:" + intent.DirectionCIToGH
)

func outbound(body string, buttons ...queue.OutboundButton) queue.OutboundMessage {
	return queue.OutboundMessage{Body: body, Buttons: buttons}
}

func button(id, title string) queue.OutboundButton {
	return queue.OutboundButton{ID: id, Title: title}
}

func msgGreeting(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Bienvenue sur KupaPay 👋\nJe peux consulter les taux de change, demander un devis ou vous orienter vers l'assistance.\n\n1. Taux de change\n2. Obtenir un devis\n3. Assistance\n\nRépondez par un numéro ou choisissez une option.",
			button(btnMenuRate, "Taux de change"),
			button(btnMenuQuote, "Obtenir un devis"),
			button(btnMenuSupport, "Assistance"),
		)
	}
	return outbound("Welcome to KupaPay 👋\nI can check exchange rates, request a quote, or direct you to support.\n\n1. Check exchange rates\n2. Get a quote\n3. Contact support\n\nReply with a number or tap an option.",
		button(btnMenuRate, "Exchange rates"),
		button(btnMenuQuote, "Get a quote"),
		button(btnMenuSupport, "Contact support"),
	)
}

func msgAskRateDirection(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Quel taux souhaitez-vous consulter ?\n\n1. 🇬🇭 Ghana → 🇨🇮 Côte d’Ivoire\n2. 🇨🇮 Côte d’Ivoire → 🇬🇭 Ghana\n\nRépondez par 1 ou 2.",
			button(btnDirectionGH, "Ghana → Côte d’Ivoire"),
			button(btnDirectionCI, "Côte d’Ivoire → Ghana"),
		)
	}
	return outbound("Which exchange rate would you like to check?\n\n1. 🇬🇭 Ghana → 🇨🇮 Côte d’Ivoire\n2. 🇨🇮 Côte d’Ivoire → 🇬🇭 Ghana\n\nReply with 1 or 2.",
		button(btnDirectionGH, "Ghana → Côte d’Ivoire"),
		button(btnDirectionCI, "Côte d’Ivoire → Ghana"),
	)
}

func msgAskQuoteDirection(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Dans quel sens souhaitez-vous obtenir un devis ?\n\n1. 🇬🇭 Ghana → 🇨🇮 Côte d’Ivoire\n2. 🇨🇮 Côte d’Ivoire → 🇬🇭 Ghana\n\nRépondez par 1 ou 2.",
			button(btnDirectionGH, "Ghana → Côte d’Ivoire"),
			button(btnDirectionCI, "Côte d’Ivoire → Ghana"),
		)
	}
	return outbound("Which direction should the quote cover?\n\n1. 🇬🇭 Ghana → 🇨🇮 Côte d’Ivoire\n2. 🇨🇮 Côte d’Ivoire → 🇬🇭 Ghana\n\nReply with 1 or 2.",
		button(btnDirectionGH, "Ghana → Côte d’Ivoire"),
		button(btnDirectionCI, "Côte d’Ivoire → Ghana"),
	)
}

func msgAskQuoteAmount(lang, direction string) queue.OutboundMessage {
	source := sourceCurrency(direction)
	if lang == "fr" {
		return outbound(fmt.Sprintf("Quel montant positif souhaitez-vous envoyer en %s ?", source))
	}
	return outbound(fmt.Sprintf("How much would you like to send in %s? Please enter a positive amount.", source))
}

func msgRate(lang string, quote *coreapi.Rate, direction string) queue.OutboundMessage {
	base := quote.Base
	if base == "" {
		base = sourceCurrency(direction)
	}
	destination := quote.Quote
	if destination == "" {
		destination = destinationCurrency(direction)
	}

	if lang == "fr" {
		message := fmt.Sprintf("Taux %s → %s\nAchat : 1 %s = %s %s\nMoyen : 1 %s = %s %s\nVente : 1 %s = %s %s",
			base, destination,
			base, rateString(quote.BuyRate), destination,
			base, rateString(quote.MidRate), destination,
			base, rateString(quote.SellRate), destination)
		if quote.UpdatedAt != "" {
			message += "\nMis à jour : " + quote.UpdatedAt
		}
		message += "\n\nSouhaitez-vous de l'aide pour autre chose ?"
		return outbound(message)
	}

	message := fmt.Sprintf("Exchange rates %s → %s\nBuy: 1 %s = %s %s\nMid: 1 %s = %s %s\nSell: 1 %s = %s %s",
		base, destination,
		base, rateString(quote.BuyRate), destination,
		base, rateString(quote.MidRate), destination,
		base, rateString(quote.SellRate), destination)
	if quote.UpdatedAt != "" {
		message += "\nUpdated: " + quote.UpdatedAt
	}
	message += "\n\nWould you like help with anything else?"
	return outbound(message)
}

func msgQuote(lang string, quote *coreapi.Quote, direction string) queue.OutboundMessage {
	source := sourceCurrency(direction)
	destination := destinationCurrency(direction)

	var message string
	if lang == "fr" {
		message = fmt.Sprintf("Devis KupaPay\nMontant : %s %s\nSens : %s → %s",
			quote.Amount.String(), source, source, destination)
		if quote.ExchangeRate != nil {
			message += fmt.Sprintf("\nTaux indiqué : %s", quote.ExchangeRate.String())
		}
		if quote.Fee != nil {
			message += fmt.Sprintf("\nFrais indiqués : %s (devise non précisée)", quote.Fee.String())
		}
		if quote.ID != "" {
			message += "\nID du devis : " + quote.ID
		}
		if quote.ExpiresAt != "" {
			message += "\nExpiration : " + quote.ExpiresAt
		}
		message += "\nCe devis ne lance pas de transfert."
		message += "\n\nSouhaitez-vous de l'aide pour autre chose ?"
		return outbound(message)
	}

	message = fmt.Sprintf("KupaPay quote\nAmount: %s %s\nDirection: %s → %s",
		quote.Amount.String(), source, source, destination)
	if quote.ExchangeRate != nil {
		message += fmt.Sprintf("\nExchange rate returned: %s", quote.ExchangeRate.String())
	}
	if quote.Fee != nil {
		message += fmt.Sprintf("\nFee returned: %s (currency not specified)", quote.Fee.String())
	}
	if quote.ID != "" {
		message += "\nQuote ID: " + quote.ID
	}
	if quote.ExpiresAt != "" {
		message += "\nExpires: " + quote.ExpiresAt
	}
	message += "\nThis quote does not start a transfer."
	message += "\n\nWould you like help with anything else?"
	return outbound(message)
}

func msgUnavailable(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je n'arrive pas à consulter les taux pour le moment. Réessayez dans un instant.")
	}
	return outbound("I couldn't retrieve the exchange rates just now. Please try again in a moment.")
}

func msgQuoteUnavailable(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je n'arrive pas à obtenir le devis pour le moment. Veuillez réessayer dans un instant.")
	}
	return outbound("I couldn't get a quote just now. Please try again in a moment.")
}

func msgClarify(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je peux consulter les taux de change, demander un devis ou vous orienter vers l'assistance.\n\n1. Taux de change\n2. Obtenir un devis\n3. Assistance\n\nRépondez par un numéro ou choisissez une option.",
			button(btnMenuRate, "Taux de change"),
			button(btnMenuQuote, "Obtenir un devis"),
			button(btnMenuSupport, "Assistance"),
		)
	}
	return outbound("I can check exchange rates, request a quote, or direct you to support.\n\n1. Check exchange rates\n2. Get a quote\n3. Contact support\n\nReply with a number or tap an option.",
		button(btnMenuRate, "Exchange rates"),
		button(btnMenuQuote, "Get a quote"),
		button(btnMenuSupport, "Contact support"),
	)
}

func msgCancel(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("D'accord. Aucune opération n'a été effectuée.")
	}
	return outbound("Okay. No operation was performed.")
}

func msgHandoff(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je ne peux pas vous mettre directement en relation ici. Veuillez contacter l'assistance KupaPay par son canal officiel.")
	}
	return outbound("I can't connect you directly here. Please contact KupaPay support through its official support channel.")
}

func msgOutOfScope(lang string) queue.OutboundMessage {
	if lang == "fr" {
		return outbound("Je peux consulter les taux de change, demander un devis ou vous orienter vers l'assistance.\n\n1. Taux de change\n2. Obtenir un devis\n3. Assistance",
			button(btnMenuRate, "Taux de change"),
			button(btnMenuQuote, "Obtenir un devis"),
			button(btnMenuSupport, "Assistance"),
		)
	}
	return outbound("I can check exchange rates, request a quote, or direct you to support.\n\n1. Check exchange rates\n2. Get a quote\n3. Contact support",
		button(btnMenuRate, "Exchange rates"),
		button(btnMenuQuote, "Get a quote"),
		button(btnMenuSupport, "Contact support"),
	)
}

func rateString(value decimal.Decimal) string {
	return value.StringFixed(4)
}
