defmodule RealtimeElixirWeb.AuthWebSocketPlug do
  @moduledoc """
  Extracts single-use WebSocket auth tickets from `Sec-WebSocket-Protocol`
  (`bidpulse-ticket.<ticket>`), strips the secret from protocol headers, rejects
  query-string tickets, and delegates to Phoenix's WebSocket transport.
  """
  @behaviour Plug

  import Plug.Conn

  alias Phoenix.Socket.Transport
  alias Phoenix.Transports.WebSocket

  @ticket_prefix "bidpulse-ticket."
  @ticket_header "x-bidpulse-ws-ticket"
  @max_ticket_bytes 256

  @impl true
  def init(opts), do: opts

  @impl true
  def call(%{path_info: ["socket", "websocket"]} = conn, _opts) do
    case prepare_ws_conn(conn) do
      {:ok, prepared_conn} ->
        ws_config =
          Transport.load_config(
            [
              check_origin: {RealtimeElixirWeb.Endpoint, :check_origin?, []},
              connect_info: [:x_headers],
              subprotocols: ["bidpulse.v1"],
              timeout: 45_000
            ],
            WebSocket
          )

        WebSocket.call(
          prepared_conn,
          {RealtimeElixirWeb.Endpoint, RealtimeElixirWeb.UserSocket, ws_config}
        )
        |> halt()

      {:error, :query_ticket_forbidden, halted_conn} ->
        halted_conn
        |> send_resp(403, "")
        |> halt()
    end
  end

  def call(conn, _opts), do: conn

  @spec prepare_ws_conn(Plug.Conn.t()) ::
          {:ok, Plug.Conn.t()} | {:error, :query_ticket_forbidden, Plug.Conn.t()}
  def prepare_ws_conn(conn) do
    conn = fetch_query_params(conn)

    if Map.has_key?(conn.query_params, "ws_ticket") do
      {:error, :query_ticket_forbidden, conn}
    else
      {ticket, updated_headers} = extract_subprotocol_ticket(conn.req_headers)

      headers =
        updated_headers
        |> Enum.reject(fn {k, _v} -> k == @ticket_header end)
        |> maybe_put_ticket_header(ticket)

      {:ok, %{conn | req_headers: headers}}
    end
  end

  defp extract_subprotocol_ticket(req_headers) do
    raw_protocols =
      for {"sec-websocket-protocol", val} <- req_headers,
          proto <- String.split(val, ","),
          trimmed = String.trim(proto),
          trimmed != "",
          do: trimmed

    {ticket, remaining} =
      Enum.reduce(raw_protocols, {nil, []}, fn proto, {found_ticket, acc} ->
        case parse_ticket_protocol(proto) do
          {:ok, tok} when is_nil(found_ticket) -> {tok, acc}
          {:ok, _tok} -> {found_ticket, acc}
          :ignore -> {found_ticket, acc ++ [proto]}
        end
      end)

    cleaned_headers =
      req_headers
      |> Enum.reject(fn {k, _v} -> k == "sec-websocket-protocol" end)
      |> maybe_put_subprotocol_header(remaining)

    {ticket, cleaned_headers}
  end

  defp parse_ticket_protocol(@ticket_prefix <> ticket)
       when byte_size(ticket) > 0 and byte_size(ticket) <= @max_ticket_bytes do
    {:ok, ticket}
  end

  defp parse_ticket_protocol(_), do: :ignore

  defp maybe_put_subprotocol_header(headers, []), do: headers

  defp maybe_put_subprotocol_header(headers, protos) do
    [{"sec-websocket-protocol", Enum.join(protos, ", ")} | headers]
  end

  defp maybe_put_ticket_header(headers, nil), do: headers
  defp maybe_put_ticket_header(headers, ticket), do: [{@ticket_header, ticket} | headers]
end
