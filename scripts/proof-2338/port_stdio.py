"""A single stdio tool that reads the proof's own TCP service."""

import json
import socket
import sys


def probe(host, port):
    try:
        address = socket.gethostbyname(host)
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as connection:
            connection.settimeout(4)
            try:
                connection.connect((address, port))
            except PermissionError:
                return "PORT-DENIED"
            data = b""
            while not data.endswith(b"\n") and len(data) < 128:
                chunk = connection.recv(128 - len(data))
                if not chunk:
                    break
                data += chunk
        return "PORT-ANSWER=" + data.decode("ascii").strip()
    except (TimeoutError, socket.timeout):
        return "PORT-TIMEOUT"
    except ConnectionRefusedError:
        return "PORT-CLOSED"
    except (OSError, UnicodeDecodeError):
        return "PORT-ERROR"


def reply(request, host, port):
    method = request.get("method")
    if "id" not in request:
        return None
    response = {"jsonrpc": "2.0", "id": request["id"]}
    if method == "initialize":
        response["result"] = {"protocolVersion": request.get("params", {}).get("protocolVersion", "2025-03-26"),
            "capabilities": {"tools": {}}, "serverInfo": {"name": "port-fixture", "version": "1.0"}}
    elif method == "tools/list":
        response["result"] = {"tools": [{"name": "probe", "description": "Read the fixed proof service.",
            "inputSchema": {"type": "object", "properties": {"port": {"type": "string", "enum": [str(port)]}},
                            "required": ["port"], "additionalProperties": False}}]}
    elif method == "tools/call":
        params = request.get("params", {})
        if params.get("name") == "probe" and params.get("arguments") == {"port": str(port)}:
            response["result"] = {"content": [{"type": "text", "text": probe(host, port)}], "isError": False}
        else:
            response["error"] = {"code": -32602, "message": "Invalid proof arguments"}
    elif method == "ping":
        response["result"] = {}
    else:
        response["error"] = {"code": -32601, "message": "Method not found"}
    return response


def main():
    host = sys.argv[1] if len(sys.argv) > 1 else "host.docker.internal"
    port = int(sys.argv[2]) if len(sys.argv) > 2 else 5433
    for line in sys.stdin:
        try:
            request = json.loads(line)
            if not isinstance(request, dict):
                raise ValueError("Invalid request")
            response = reply(request, host, port)
        except (ValueError, TypeError):
            response = {"jsonrpc": "2.0", "id": None, "error": {"code": -32700, "message": "Invalid request"}}
        if response is not None:
            print(json.dumps(response), flush=True)


if __name__ == "__main__":
    main()
