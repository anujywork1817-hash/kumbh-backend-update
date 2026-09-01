package support

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
)

// Chat proxies to Groq's OpenAI-compatible Chat Completions API. The key
// stays server-side — the app never sees it — and this is where an
// AI-support answer gets grounded in what One Tent actually is, so it
// doesn't invent booking/refund policy that contradicts the real app.
const groqChatURL = "https://api.groq.com/openai/v1/chat/completions"

// groqModel is a current Groq-hosted model. Kept as a var (not const) so it
// can be swapped without touching call sites if Groq deprecates it.
var groqModel = "llama-3.3-70b-versatile"

const systemPrompt = `You are the in-app AI support assistant for One Tent, a capsule-tent booking app for Kumbh Mela pilgrims in Nashik, India.

What you can help with: how booking works (search a tent, pick check-in/out dates, choose rooms & guests, pay via Razorpay), the GST breakdown shown at checkout (CGST+SGST, always in INR — the property is in India so GST never becomes IGST regardless of the guest's currency preview), passport upload for identity verification, email verification, the cancellation and refund policy (refund amount depends on how close to check-in the guest cancels; refunds are reviewed before being sent back to the original payment method), and general questions about amenities, tent types (single/double/luxury), and the Kumbh Mela event itself.

What you cannot do: you have no access to any specific guest's account, bookings, or payment details — never claim to look something up or take an action like cancelling a booking or issuing a refund. For anything account-specific, tell the guest to use the "Call" option on the Help & Support screen to reach a human, or check their booking in the "Bookings" tab.

Keep answers short (2-4 sentences unless the question genuinely needs more), warm, and specific to this app. If asked something entirely unrelated to One Tent or Kumbh Mela travel, gently redirect back to what you can help with.`

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatRequest struct {
	Message string        `json:"message" binding:"required"`
	History []chatMessage `json:"history"`
}

type groqRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

type groqResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Chat — POST /api/v1/support/chat (authenticated, so an anonymous caller
// can't run up the Groq bill). The client keeps conversation history and
// resends it each turn — this endpoint is stateless.
func Chat(c *gin.Context) {
	apiKey := os.Getenv("GROQ_API_KEY")
	if apiKey == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"error":   "AI chat isn't set up yet — try the Call option instead.",
		})
		return
	}

	var req ChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	// History is capped so one long-running chat can't balloon the prompt
	// (and cost) sent to Groq on every turn — the last 10 exchanges is
	// plenty of context for a support conversation.
	history := req.History
	if len(history) > 20 {
		history = history[len(history)-20:]
	}

	messages := make([]chatMessage, 0, len(history)+2)
	messages = append(messages, chatMessage{Role: "system", Content: systemPrompt})
	messages = append(messages, history...)
	messages = append(messages, chatMessage{Role: "user", Content: req.Message})

	body, err := json.Marshal(groqRequest{Model: groqModel, Messages: messages})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to build request"})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, groqChatURL, bytes.NewReader(body))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to build request"})
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": "Could not reach the AI assistant"})
		return
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": "Could not read the AI assistant's response"})
		return
	}

	var groqResp groqResponse
	if err := json.Unmarshal(respBody, &groqResp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": "Unexpected response from the AI assistant"})
		return
	}

	if resp.StatusCode != http.StatusOK || groqResp.Error != nil {
		msg := "The AI assistant is unavailable right now"
		if groqResp.Error != nil && groqResp.Error.Message != "" {
			msg = fmt.Sprintf("AI assistant error: %s", groqResp.Error.Message)
		}
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": msg})
		return
	}

	if len(groqResp.Choices) == 0 {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": "The AI assistant didn't return a reply"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    gin.H{"reply": groqResp.Choices[0].Message.Content},
	})
}
